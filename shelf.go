package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Read-only view of TubeShelf's library: its playlists and the videos
// checked as watched. ytpl never writes it.

type shelfLibrary struct {
	Spaces []struct {
		Name  string `json:"name"`
		Items []struct {
			ID    string `json:"id"`
			Kind  string `json:"kind"`
			YTID  string `json:"ytid"`
			Title string `json:"title"`
		} `json:"items"`
		Tracks map[string]struct {
			Videos  []struct{ ID string } `json:"videos"`
			Watched []string              `json:"watched"`
		} `json:"tracks"`
	} `json:"spaces"`
}

type shelfPlaylist struct {
	YTID, Title string
	Spaces      []string
	Watched     map[string]bool
	Followed    bool
}

func shelfPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "TubeShelf", "library.json")
}

func loadShelf() ([]*shelfPlaylist, error) {
	data, err := os.ReadFile(shelfPath())
	if err != nil {
		return nil, errors.New("bibliothèque TubeShelf introuvable (" + shelfPath() + ")")
	}
	var lib shelfLibrary
	if err := json.Unmarshal(data, &lib); err != nil {
		return nil, fmt.Errorf("bibliothèque TubeShelf illisible : %w", err)
	}
	byID := map[string]*shelfPlaylist{}
	var out []*shelfPlaylist
	for _, sp := range lib.Spaces {
		for _, it := range sp.Items {
			if it.Kind != "playlist" || it.YTID == "" {
				continue
			}
			p := byID[it.YTID]
			if p == nil {
				p = &shelfPlaylist{YTID: it.YTID, Title: it.Title, Watched: map[string]bool{}}
				byID[it.YTID] = p
				out = append(out, p)
			}
			p.Spaces = append(p.Spaces, sp.Name)
			if t, ok := sp.Tracks[it.ID]; ok && len(t.Videos) > 0 {
				p.Followed = true
				for _, id := range t.Watched {
					p.Watched[id] = true
				}
			}
		}
	}
	return out, nil
}

// findShelf finds a playlist by name: the exact title first, else the one
// title containing it.
func findShelf(name string) (*shelfPlaylist, error) {
	all, err := loadShelf()
	if err != nil {
		return nil, err
	}
	q := strings.ToLower(strings.TrimSpace(name))
	var hits []*shelfPlaylist
	for _, p := range all {
		t := strings.ToLower(p.Title)
		if t == q || p.YTID == name {
			return p, nil
		}
		if strings.Contains(t, q) {
			hits = append(hits, p)
		}
	}
	switch len(hits) {
	case 1:
		return hits[0], nil
	case 0:
		return nil, fmt.Errorf("aucune playlist TubeShelf ne contient %q", name)
	}
	slices.SortFunc(hits, func(a, b *shelfPlaylist) int { return strings.Compare(a.Title, b.Title) })
	var b strings.Builder
	fmt.Fprintf(&b, "%q correspond à plusieurs playlists TubeShelf, précise :", name)
	for _, p := range hits[:min(len(hits), 10)] {
		fmt.Fprintf(&b, "\n  - %s", p.Title)
	}
	return nil, errors.New(b.String())
}

// shelfWatched is what TubeShelf has checked for a playlist, if it knows it.
func shelfWatched(ytid string) (map[string]bool, bool) {
	all, err := loadShelf()
	if err != nil {
		return nil, false
	}
	for _, p := range all {
		if p.YTID == ytid && p.Followed {
			return p.Watched, true
		}
	}
	return nil, false
}

func playlistURL(id string) string {
	return "https://www.youtube.com/playlist?list=" + id
}
