package player

import (
	"bytes"
	"encoding/binary"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// These tests drive a real mpv, with sound turned off, because the IPC protocol
// and its timing are the point. They're skipped where mpv isn't installed.
func startMpv(t *testing.T) *Mpv {
	t.Helper()
	path, err := exec.LookPath("mpv.exe")
	if err != nil {
		path, err = exec.LookPath("mpv")
	}
	if err != nil {
		t.Skip("mpv is not installed")
	}
	p, err := Start(path, "--ao=null", "--no-config")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}

// writeSilence creates a silent WAV file lasting the given number of seconds.
func writeSilence(t *testing.T, seconds int) string {
	t.Helper()
	const rate = 8000
	size := uint32(rate * seconds)
	path := filepath.Join(t.TempDir(), "silence.wav")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	le := binary.LittleEndian
	file.WriteString("RIFF")
	binary.Write(file, le, 36+size)
	file.WriteString("WAVEfmt ")
	binary.Write(file, le, uint32(16))
	binary.Write(file, le, uint16(1)) // PCM
	binary.Write(file, le, uint16(1)) // Mono
	binary.Write(file, le, uint32(rate))
	binary.Write(file, le, uint32(rate))
	binary.Write(file, le, uint16(1))
	binary.Write(file, le, uint16(8))
	file.WriteString("data")
	binary.Write(file, le, size)
	silence := make([]byte, size)
	for i := range silence {
		silence[i] = 128
	}
	file.Write(silence)
	return path
}

func waitFor(t *testing.T, p *Mpv, what string, check func(Status) bool) Status {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		status, err := p.Status()
		if err != nil {
			t.Fatal(err)
		}
		if check(status) {
			return status
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
	return Status{}
}

func playing(s Status) bool { return s.Position > 0 }

func TestIdleStatusIsUnknown(t *testing.T) {
	p := startMpv(t)
	status, err := p.Status()
	if err != nil {
		t.Fatal(err)
	}
	if status.Position != -1 || status.Duration != -1 {
		t.Fatalf("got %+v", status)
	}
	if status.Finished {
		t.Fatal("nothing has finished")
	}
}

func TestPlayPauseSeekAndVolume(t *testing.T) {
	p := startMpv(t)
	p.Play(writeSilence(t, 30), nil, 0)
	status := waitFor(t, p, "playback", playing)
	if status.Duration < 29 || status.Duration > 31 {
		t.Fatalf("got duration %v", status.Duration)
	}

	p.TogglePause()
	paused := waitFor(t, p, "pause", func(s Status) bool { return s.Paused })
	time.Sleep(200 * time.Millisecond)
	// The last frame can still land just after pausing, which moves the position
	// a few milliseconds. Anything still playing would have moved 200.
	if later, _ := p.Status(); later.Position-paused.Position > 0.1 {
		t.Fatalf("position moved while paused: %v -> %v", paused.Position, later.Position)
	}
	p.TogglePause()
	waitFor(t, p, "resume", func(s Status) bool { return !s.Paused })

	before, _ := p.Status()
	p.Seek(10)
	waitFor(t, p, "seek forward", func(s Status) bool { return s.Position >= before.Position+9 })
	p.Seek(-5)
	waitFor(t, p, "seek back", func(s Status) bool { return s.Position < before.Position+9 })

	p.ChangeVolume(-5)
	waitFor(t, p, "volume", func(s Status) bool { return s.Volume == 95 })
	p.SetVolume(40)
	waitFor(t, p, "set volume", func(s Status) bool { return s.Volume == 40 })
}

func TestPlayingResumesAPausedPlayer(t *testing.T) {
	p := startMpv(t)
	path := writeSilence(t, 30)
	p.TogglePause()
	waitFor(t, p, "pause", func(s Status) bool { return s.Paused })
	p.Play(path, nil, 0)
	waitFor(t, p, "playback", func(s Status) bool { return s.Position > 0 && !s.Paused })
}

func TestATrackEndingIsReportedExactlyOnce(t *testing.T) {
	p := startMpv(t)
	p.Play(writeSilence(t, 1), nil, 0)
	waitFor(t, p, "end of track", func(s Status) bool { return s.Finished })
	time.Sleep(100 * time.Millisecond)
	if status, _ := p.Status(); status.Finished {
		t.Fatal("reported twice")
	}
}

func TestStoppingOrReplacingATrackDoesNotCountAsFinishing(t *testing.T) {
	p := startMpv(t)
	path := writeSilence(t, 30)

	p.Play(path, nil, 0)
	waitFor(t, p, "playback", playing)
	p.Play(path, nil, 0)
	waitFor(t, p, "playback", playing)
	p.Stop()
	time.Sleep(300 * time.Millisecond)
	if status, _ := p.Status(); status.Finished {
		t.Fatal("stopping counted as finishing")
	}
}

func TestAFileThatCannotPlayIsReportedSoTheQueueMovesOn(t *testing.T) {
	p := startMpv(t)
	p.Play(filepath.Join(t.TempDir(), "missing.webm"), nil, 0)
	waitFor(t, p, "failure", func(s Status) bool { return s.Finished })
}

func TestOnlyATrackThatCouldNotPlayCountsAsFailed(t *testing.T) {
	p := startMpv(t)
	p.Play(writeSilence(t, 1), nil, 0)
	if status := waitFor(t, p, "end of track", func(s Status) bool { return s.Finished }); status.Failed {
		t.Fatal("a track that played to its end should not count as failed")
	}
	p.Play(filepath.Join(t.TempDir(), "missing.webm"), nil, 0)
	if status := waitFor(t, p, "failure", func(s Status) bool { return s.Finished }); !status.Failed {
		t.Fatal("a track that could not play should count as failed")
	}
}

func TestPlayCanStartPartWayThrough(t *testing.T) {
	p := startMpv(t)
	status := func() Status {
		p.Play(writeSilence(t, 30), nil, 20)
		return waitFor(t, p, "playback", playing)
	}()
	if status.Position < 19 {
		t.Fatalf("started at %v", status.Position)
	}
}

func TestPlayStreamsAURLAndSendsItsHeaders(t *testing.T) {
	data, err := os.ReadFile(writeSilence(t, 30))
	if err != nil {
		t.Fatal(err)
	}
	type seen struct{ userAgent, language, mode string }
	requests := make(chan seen, 16)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case requests <- seen{r.UserAgent(), r.Header.Get("Accept-Language"), r.Header.Get("Sec-Fetch-Mode")}:
		default:
		}
		http.ServeContent(w, r, "a.wav", time.Time{}, bytes.NewReader(data))
	}))
	defer server.Close()

	p := startMpv(t)
	p.Play(server.URL+"/a.wav", map[string]string{
		"User-Agent":      "Agent, with a comma",
		"Accept-Language": "en-us,en;q=0.5",
		"Sec-Fetch-Mode":  "navigate",
	}, 0)
	waitFor(t, p, "playback", playing)
	got := <-requests
	want := seen{"Agent, with a comma", "en-us,en;q=0.5", "navigate"}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestARejectedStreamCountsAsFailed(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "expired", http.StatusForbidden)
	}))
	defer server.Close()

	p := startMpv(t)
	p.Play(server.URL+"/a.wav", nil, 0)
	if status := waitFor(t, p, "failure", func(s Status) bool { return s.Finished }); !status.Failed {
		t.Fatal("a rejected stream should count as failed")
	}
}

func TestCommandsArriveInOrder(t *testing.T) {
	p := startMpv(t)
	path := writeSilence(t, 30)
	for range 50 {
		p.Stop()
		p.Play(path, nil, 0)
	}
	waitFor(t, p, "playback", playing)
}

func TestCloseEndsTheProcess(t *testing.T) {
	p := startMpv(t)
	p.Close()
	select {
	case <-p.exited:
	default:
		t.Fatal("mpv is still running")
	}
	if _, err := p.Status(); !errors.Is(err, ErrClosed) {
		t.Fatalf("got %v", err)
	}
}

func TestAKilledPlayerIsDetected(t *testing.T) {
	p := startMpv(t)
	p.cmd.Process.Kill()
	<-p.closed
	if _, err := p.Status(); !errors.Is(err, ErrClosed) {
		t.Fatalf("got %v", err)
	}
	p.Load("anything") // Must not panic or block.
}

func TestAMissingProgramIsAnError(t *testing.T) {
	if _, err := Start(filepath.Join(t.TempDir(), "no-such-mpv.exe")); err == nil {
		t.Fatal("expected an error")
	}
}
