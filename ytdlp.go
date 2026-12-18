package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

type entry struct {
	ID       string  `json:"id"`
	Title    string  `json:"title"`
	Duration float64 `json:"duration"`
	Channel  string  `json:"channel"`
	Uploader string  `json:"uploader"`
}

type playlist struct {
	ID       string  `json:"id"`
	Title    string  `json:"title"`
	Type     string  `json:"_type"`
	Channel  string  `json:"channel"`
	Uploader string  `json:"uploader"`
	Entries  []entry `json:"entries"`
}

// channel is who made the playlist, as YouTube names them.
func (p *playlist) channel() string {
	if p.Channel != "" {
		return p.Channel
	}
	return p.Uploader
}

type videoInfo struct {
	Title     string                     `json:"title"`
	Language  string                     `json:"language"`
	Subtitles map[string]json.RawMessage `json:"subtitles"`
	AutoCaps  map[string]json.RawMessage `json:"automatic_captions"`
}

type subTrack struct {
	Key  string
	Auto bool
	Note string
}

type runner struct {
	ytdlp   string
	ffmpeg  string
	cookies string
}

func (r *runner) base() []string {
	args := []string{"--ignore-config"}
	if r.cookies != "" {
		args = append(args, "--cookies-from-browser", r.cookies)
	}
	if r.ffmpeg != "" {
		args = append(args, "--ffmpeg-location", r.ffmpeg)
	}
	return args
}

func (r *runner) capture(ctx context.Context, args ...string) ([]byte, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, r.ytdlp, append(r.base(), args...)...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := lastLine(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, errors.New(msg)
	}
	return stdout.Bytes(), nil
}

func (r *runner) fetchPlaylist(ctx context.Context, url string) (*playlist, error) {
	out, err := r.capture(ctx, "--flat-playlist", "--yes-playlist", "-J", url)
	if err != nil {
		return nil, err
	}
	var pl playlist
	if err := json.Unmarshal(out, &pl); err != nil {
		return nil, fmt.Errorf("réponse yt-dlp illisible : %w", err)
	}
	if pl.Type != "playlist" {
		var v entry
		_ = json.Unmarshal(out, &v)
		pl = playlist{Title: v.Title, Channel: v.Channel, Uploader: v.Uploader, Entries: []entry{v}}
	}
	if len(pl.Entries) == 0 {
		return nil, errors.New("aucune vidéo trouvée dans cette playlist")
	}
	return &pl, nil
}

// fetchVideo extracts the full info once; the JSON is reused for the download
// so YouTube is only queried a single time per video.
func (r *runner) fetchVideo(ctx context.Context, id, jsonPath string) (*videoInfo, error) {
	out, err := r.capture(ctx, "--no-playlist", "-J", videoURL(id))
	if err != nil {
		return nil, err
	}
	var v videoInfo
	if err := json.Unmarshal(out, &v); err != nil {
		return nil, fmt.Errorf("infos vidéo illisibles : %w", err)
	}
	if err := os.WriteFile(jsonPath, out, 0o600); err != nil {
		return nil, err
	}
	return &v, nil
}

// pickSubs chooses one track per wanted language: manual subtitles first
// (exact code, then regional variant like fr-FR), then YouTube's automatic
// captions, which include auto-translations into most languages.
func pickSubs(v *videoInfo, langs []string, allowAuto bool) (picked []subTrack, missing []string) {
	for _, lang := range langs {
		if t, ok := findTrack(v.Subtitles, lang); ok {
			picked = append(picked, subTrack{Key: t, Note: "manuels"})
			continue
		}
		if allowAuto {
			if t, ok := findTrack(v.AutoCaps, lang); ok {
				note := "auto-générés"
				if v.Language != "" && baseLang(v.Language) != baseLang(lang) {
					note = "auto-traduits depuis " + v.Language
				}
				picked = append(picked, subTrack{Key: t, Auto: true, Note: note})
				continue
			}
		}
		missing = append(missing, lang)
	}
	return picked, missing
}

func findTrack(tracks map[string]json.RawMessage, lang string) (string, bool) {
	if len(tracks) == 0 {
		return "", false
	}
	for _, k := range []string{lang, lang + "-orig"} {
		if _, ok := tracks[k]; ok {
			return k, true
		}
	}
	var variants []string
	for k := range tracks {
		if strings.EqualFold(baseLang(k), lang) && !strings.HasSuffix(k, "-orig") {
			variants = append(variants, k)
		}
	}
	if len(variants) == 0 {
		return "", false
	}
	slices.Sort(variants)
	return variants[0], true
}

func baseLang(code string) string {
	b, _, _ := strings.Cut(code, "-")
	return strings.ToLower(b)
}

type downloadOpts struct {
	infoJSON  string
	outTmpl   string
	container string
	quality   int
	subs      []subTrack
	embed     bool
	pathFile  string
	track     *tracker
	videoID   string
}

// download runs yt-dlp, and once more with fresh links when it fails: the
// links of the info fetched before expire, or YouTube refuses them (403).
func (r *runner) download(ctx context.Context, o downloadOpts) (string, error) {
	video, err := r.downloadOnce(ctx, o)
	if err == nil || ctx.Err() != nil || o.videoID == "" {
		return video, err
	}
	fmt.Println("  ⚠ échec, nouvel essai avec des liens frais…")
	o.track.stage("préparation")
	if _, ferr := r.fetchVideo(ctx, o.videoID, o.infoJSON); ferr != nil {
		return "", err
	}
	_ = os.Remove(o.pathFile)
	return r.downloadOnce(ctx, o)
}

func (r *runner) downloadOnce(ctx context.Context, o downloadOpts) (string, error) {
	sort := []string{"res"}
	if o.quality > 0 {
		sort[0] = fmt.Sprintf("res:%d", o.quality)
	}
	if o.container == "mp4" {
		sort = append(sort, "vcodec:h264", "acodec:m4a")
	}
	args := append(r.base(),
		"--load-info-json", o.infoJSON,
		"-f", "bv*+ba/b",
		"-S", strings.Join(sort, ","),
		"--merge-output-format", o.container,
		"-o", o.outTmpl,
		"--print-to-file", "after_move:filepath", o.pathFile,
		"--no-overwrites",
		"--ignore-errors",
		"--quiet", "--progress", "--newline",
		"--progress-template", progressTemplate,
	)
	if o.container == "mp4" {
		args = append(args, "--remux-video", "mp4")
	}

	if len(o.subs) > 0 {
		var keys []string
		hasManual, hasAuto := false, false
		for _, s := range o.subs {
			keys = append(keys, "^"+regexp.QuoteMeta(s.Key)+"$")
			hasAuto = hasAuto || s.Auto
			hasManual = hasManual || !s.Auto
		}
		args = append(args, "--sub-langs", strings.Join(keys, ","), "--convert-subs", "srt")
		if hasManual {
			args = append(args, "--write-subs")
		}
		if hasAuto {
			args = append(args, "--write-auto-subs")
		}
		if o.embed {
			args = append(args, "--embed-subs")
		}
	}

	cmd := exec.CommandContext(ctx, r.ytdlp, args...)
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", err
	}
	readProgress(stdout, o.track, os.Stdout)
	runErr := cmd.Wait()
	o.track.endLine()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}

	// --ignore-errors lets a failed subtitle track (YouTube often answers 429
	// on auto-translations) not abort the video; success = a final file exists.
	raw, err := os.ReadFile(o.pathFile)
	if err != nil || strings.TrimSpace(string(raw)) == "" {
		if runErr != nil {
			return "", fmt.Errorf("yt-dlp a échoué (%v)", runErr)
		}
		return "", errors.New("yt-dlp n'a pas indiqué le fichier final")
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	return strings.TrimSpace(lines[len(lines)-1]), nil
}

func subPath(video, key string) string {
	return strings.TrimSuffix(video, filepath.Ext(video)) + "." + key + ".srt"
}

func videoURL(id string) string {
	return "https://www.youtube.com/watch?v=" + id
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			return strings.TrimPrefix(l, "ERROR: ")
		}
	}
	return ""
}
