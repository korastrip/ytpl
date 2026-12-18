package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Each video being downloaded has a file in progress/, which says how far
// along it is: TubeShelf reads them to show the downloads under way, wherever
// they were started (the terminal, the app, its MCP server). The file goes
// when the video is done or failed.

type progressState struct {
	ID            string    `json:"id"`
	Title         string    `json:"title"`
	Playlist      string    `json:"playlist,omitempty"`
	PlaylistTitle string    `json:"playlistTitle,omitempty"`
	Stage         string    `json:"stage"`
	Percent       float64   `json:"percent"`
	Speed         float64   `json:"speed,omitempty"`
	ETA           int       `json:"eta,omitempty"`
	PID           int       `json:"pid"`
	Started       time.Time `json:"started"`
	Updated       time.Time `json:"updated"`
}

type tracker struct {
	st       progressState
	path     string
	written  time.Time
	terminal bool
	lineOpen bool
}

func progressDir() string { return filepath.Join(configDir(), "progress") }

func newTracker(e entry, j downloadJob) *tracker {
	now := time.Now()
	t := &tracker{
		st: progressState{
			ID: e.ID, Title: e.Title, Playlist: j.playlist, PlaylistTitle: j.playlistTitle,
			Stage: "préparation", PID: os.Getpid(), Started: now,
		},
		path:     filepath.Join(progressDir(), e.ID+".json"),
		terminal: isTerminalOut(),
	}
	_ = os.MkdirAll(progressDir(), 0o755)
	cleanStale()
	t.write(true)
	return t
}

// cleanStale removes the files of the ytpl that died before removing
// theirs.
func cleanStale() {
	files, _ := filepath.Glob(filepath.Join(progressDir(), "*.json"))
	for _, f := range files {
		var st progressState
		data, err := os.ReadFile(f)
		if err != nil || json.Unmarshal(data, &st) != nil {
			continue
		}
		if st.PID != os.Getpid() && !processAlive(st.PID) {
			_ = os.Remove(f)
		}
	}
}

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// stage says what the download is doing now, as the sentence TubeShelf
// shows.
func (t *tracker) stage(name string) {
	t.endLine()
	t.st.Stage, t.st.Percent, t.st.Speed, t.st.ETA = name, 0, 0, 0
	t.write(true)
}

func (t *tracker) progress(stage string, pct, speed float64, eta int) {
	changed := stage != t.st.Stage
	t.st.Stage, t.st.Percent, t.st.Speed, t.st.ETA = stage, pct, speed, eta
	t.write(changed || pct >= 100)
	if t.terminal {
		line := fmt.Sprintf("  %-11s %5.1f %%", stage, pct)
		if speed > 0 {
			line += "  " + humanSpeed(speed)
		}
		if eta > 0 {
			line += fmt.Sprintf("  reste %d:%02d", eta/60, eta%60)
		}
		fmt.Print("\r\033[K" + line)
		t.lineOpen = true
	}
}

func (t *tracker) endLine() {
	if t.lineOpen {
		fmt.Print("\r\033[K")
		t.lineOpen = false
	}
}

// write saves the state, at most every half second unless forced; through
// a rename, so that a reader never sees half a file.
func (t *tracker) write(force bool) {
	now := time.Now()
	if !force && now.Sub(t.written) < 500*time.Millisecond {
		return
	}
	t.written = now
	t.st.Updated = now
	data, err := json.Marshal(t.st)
	if err != nil {
		return
	}
	tmp := t.path + ".tmp"
	if os.WriteFile(tmp, data, 0o644) == nil {
		_ = os.Rename(tmp, t.path)
	}
}

func (t *tracker) close() {
	t.endLine()
	_ = os.Remove(t.path)
}

// progressTemplate makes yt-dlp print its progress as lines readProgress
// parses instead of its own bar.
const progressTemplate = "download:@@p %(info.vcodec)s %(progress.downloaded_bytes)s %(progress.total_bytes)s %(progress.total_bytes_estimate)s %(progress.speed)s %(progress.eta)s"

// readProgress passes yt-dlp's output through, turning its progress lines
// into the tracker's.
func readProgress(r io.Reader, t *tracker, out io.Writer) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Text()
		rest, ok := strings.CutPrefix(line, "@@p ")
		if !ok {
			t.endLine()
			fmt.Fprintln(out, line)
			continue
		}
		f := strings.Fields(rest)
		if len(f) < 6 {
			continue
		}
		num := func(s string) float64 {
			v, err := strconv.ParseFloat(s, 64)
			if err != nil {
				return 0
			}
			return v
		}
		done, total := num(f[1]), num(f[2])
		if total == 0 {
			total = num(f[3])
		}
		pct := 0.0
		if total > 0 {
			pct = min(100, done/total*100)
		}
		stage := "vidéo"
		switch f[0] {
		case "none":
			stage = "audio"
		case "NA":
			stage = "sous-titres"
		}
		t.progress(stage, pct, num(f[4]), int(num(f[5])))
	}
}

func humanSpeed(b float64) string {
	switch {
	case b >= 1<<20:
		return fmt.Sprintf("%.1f Mo/s", b/(1<<20))
	case b >= 1<<10:
		return fmt.Sprintf("%.0f ko/s", b/(1<<10))
	}
	return fmt.Sprintf("%.0f o/s", b)
}

func isTerminalOut() bool {
	fi, err := os.Stdout.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}
