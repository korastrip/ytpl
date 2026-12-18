package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// ytpl keeps two files in its config folder: config.json, the defaults the
// flags start from (TubeShelf's download button relies on them), and
// index.json, which video ended up in which file, so that TubeShelf can play
// it from disk.

type fileConfig struct {
	Out     string `json:"out,omitempty"`
	Quality string `json:"q,omitempty"`
	Lang    string `json:"lang,omitempty"`
	Format  string `json:"format,omitempty"`
	Downsub bool   `json:"downsub,omitempty"`
}

type indexEntry struct {
	Path          string    `json:"path"`
	Playlist      string    `json:"playlist,omitempty"`
	PlaylistTitle string    `json:"playlistTitle,omitempty"`
	Channel       string    `json:"channel,omitempty"`
	Index         int       `json:"index,omitempty"` // position in the playlist, from 1
	Title         string    `json:"title,omitempty"`
	At            time.Time `json:"at"`
}

func configDir() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "ytpl")
}

func loadFileConfig() fileConfig {
	var c fileConfig
	data, err := os.ReadFile(filepath.Join(configDir(), "config.json"))
	if err == nil {
		_ = json.Unmarshal(data, &c)
	}
	c.Out = expandHome(c.Out)
	return c
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}

func indexPath() string { return filepath.Join(configDir(), "index.json") }

func loadIndex() map[string]indexEntry {
	idx := map[string]indexEntry{}
	if data, err := os.ReadFile(indexPath()); err == nil {
		_ = json.Unmarshal(data, &idx)
	}
	return idx
}

// localFile is where a video was downloaded, if the file is still there.
func localFile(id string) (string, bool) {
	e, ok := loadIndex()[id]
	if !ok || e.Path == "" {
		return "", false
	}
	if _, err := os.Stat(e.Path); err != nil {
		return "", false
	}
	return e.Path, true
}

// recordDownload adds a video to the index. Several ytpl may run at once
// (TubeShelf starts one per click), hence the lock around read and write.
func recordDownload(id string, e indexEntry) error {
	if err := os.MkdirAll(configDir(), 0o755); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(configDir(), "index.lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)

	idx := loadIndex()
	idx[id] = e
	data, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return err
	}
	tmp := indexPath() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, indexPath())
}
