package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type config struct {
	url         string
	outDir      string
	from, to    int
	items       string
	ids         string
	shelf       string
	next        int
	unwatched   bool
	force       bool
	langs       string
	quality     string
	container   string
	auto        bool
	burn        bool
	downsub     bool
	keepSubs    bool
	list        bool
	interactive bool
	cookies     string
	ffmpeg      string
	ytdlp       string
}

func main() {
	// A caller that goes away (TubeShelf quitting) must not kill ytpl the
	// next time it prints.
	signal.Ignore(syscall.SIGPIPE)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := parseFlags(os.Args[1:])
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		fail(err)
	}
	if err := run(ctx, cfg); err != nil {
		if ctx.Err() != nil {
			fmt.Fprintln(os.Stderr, "\nInterrompu.")
			os.Exit(130)
		}
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "erreur :", err)
	os.Exit(1)
}

func parseFlags(args []string) (*config, error) {
	cfg := &config{}
	def := loadFileConfig()
	or := func(v, fallback string) string {
		if v != "" {
			return v
		}
		return fallback
	}
	fs := flag.NewFlagSet("ytpl", flag.ContinueOnError)
	fs.StringVar(&cfg.outDir, "o", or(def.Out, expandHome("~/Movies")), "dossier de sortie (un sous-dossier au nom de la playlist y est créé)")
	fs.IntVar(&cfg.from, "from", 0, "commencer à la vidéo n° N")
	fs.IntVar(&cfg.to, "to", 0, "s'arrêter à la vidéo n° N (incluse)")
	fs.StringVar(&cfg.items, "items", "", `sélection libre : "3-10", "5-", "-4", "1,3,7-9"`)
	fs.StringVar(&cfg.ids, "ids", "", "seulement ces vidéos (IDs YouTube séparés par des virgules)")
	fs.StringVar(&cfg.shelf, "shelf", "", "prendre la playlist dans TubeShelf par son nom, au lieu d'une URL")
	fs.IntVar(&cfg.next, "next", 0, "les N prochaines vidéos pas encore cochées dans TubeShelf")
	fs.BoolVar(&cfg.unwatched, "unwatched", false, "toutes les vidéos pas encore cochées dans TubeShelf")
	fs.BoolVar(&cfg.force, "force", false, "re-télécharger même si la vidéo est déjà sur le disque")
	fs.StringVar(&cfg.langs, "lang", or(def.Lang, "en"), `langue(s) des sous-titres, ex. "fr" ou "fr,en" ; "none" = pas de sous-titres`)
	fs.StringVar(&cfg.quality, "q", or(def.Quality, "best"), "qualité max : best, 4k, 1440, 1080, 720, 480, 360…")
	fs.StringVar(&cfg.container, "format", or(def.Format, "mp4"), "conteneur : mp4 ou mkv")
	fs.BoolVar(&cfg.auto, "auto", true, "utiliser les sous-titres auto-générés/auto-traduits s'il n'y en a pas de manuels")
	fs.BoolVar(&cfg.burn, "burn", false, "incruster les sous-titres dans l'image (ré-encode, ffmpeg avec libass requis)")
	fs.BoolVar(&cfg.downsub, "downsub", def.Downsub, "récupérer les sous-titres via downsub.com (contourne le blocage 429 de YouTube sur les traductions)")
	fs.BoolVar(&cfg.keepSubs, "keep-subs", false, "garder aussi les fichiers .srt à côté des vidéos")
	fs.BoolVar(&cfg.list, "list", false, "lister les vidéos de la playlist et quitter")
	fs.BoolVar(&cfg.interactive, "i", false, "mode interactif : affiche la liste et pose les questions")
	fs.StringVar(&cfg.cookies, "cookies", "", "prendre les cookies d'un navigateur (chrome, firefox, safari…) pour les vidéos privées/âge")
	fs.StringVar(&cfg.ffmpeg, "ffmpeg", "", "chemin vers ffmpeg (défaut : celui du PATH)")
	fs.StringVar(&cfg.ytdlp, "yt-dlp", "", "chemin vers yt-dlp (défaut : celui du PATH)")
	fs.Usage = func() {
		out := fs.Output()
		fmt.Fprint(out, `ytpl : télécharge une playlist YouTube avec ses sous-titres intégrés.

Usage :
  ytpl [options] "<url de la playlist>"

Exemples :
  ytpl -list "https://www.youtube.com/playlist?list=PL..."
  ytpl -from 5 -lang fr "https://www.youtube.com/playlist?list=PL..."
  ytpl -from 3 -to 10 -q 720 -lang fr,en "https://..."
  ytpl -items "1,4,8-" -q 1080 -burn "https://..."
  ytpl -from 2 -lang fr -downsub "https://..."
  ytpl -shelf objective -next 6
  ytpl -i

Mets l'URL entre guillemets (zsh interprète ? et &).

Les défauts des options se règlent dans `+filepath.Join(configDir(), "config.json")+`,
ex. {"q": "1080", "lang": "en", "downsub": true, "out": "~/Movies"}.

Options :
`)
		fs.PrintDefaults()
	}

	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if fs.NArg() == 0 {
			break
		}
		positional = append(positional, fs.Arg(0))
		args = fs.Args()[1:]
	}
	if len(positional) > 1 {
		return nil, fmt.Errorf("une seule URL attendue, reçu %d", len(positional))
	}
	if len(positional) == 1 {
		cfg.url = positional[0]
	}
	if cfg.url != "" && cfg.shelf != "" {
		return nil, errors.New("donne soit une URL, soit -shelf")
	}
	if cfg.next < 0 {
		return nil, errors.New("-next doit être positif")
	}

	if cfg.url == "" && cfg.shelf == "" && !cfg.interactive {
		if isTerminal() {
			cfg.interactive = true
		} else {
			fs.Usage()
			return nil, errors.New("URL manquante")
		}
	}
	if cfg.items != "" && (cfg.from > 0 || cfg.to > 0) {
		return nil, errors.New("-items ne se combine pas avec -from/-to")
	}
	if cfg.from < 0 || cfg.to < 0 {
		return nil, errors.New("-from et -to doivent être positifs")
	}
	cfg.container = strings.ToLower(cfg.container)
	if cfg.container != "mp4" && cfg.container != "mkv" {
		return nil, fmt.Errorf("format %q inconnu (mp4 ou mkv)", cfg.container)
	}
	if _, err := parseQuality(cfg.quality); err != nil {
		return nil, err
	}
	return cfg, nil
}

func run(ctx context.Context, cfg *config) error {
	r, err := newRunner(cfg)
	if err != nil {
		return err
	}
	in := bufio.NewReader(os.Stdin)

	if cfg.shelf != "" {
		p, err := findShelf(cfg.shelf)
		if err != nil {
			return err
		}
		fmt.Printf("TubeShelf : %s\n", p.Title)
		cfg.url = playlistURL(p.YTID)
	}
	if cfg.url == "" {
		cfg.url = ask(in, "URL de la playlist", "")
		if cfg.url == "" {
			return errors.New("URL manquante")
		}
	}

	fmt.Println("Lecture de la playlist…")
	pl, err := r.fetchPlaylist(ctx, cfg.url)
	if err != nil {
		return err
	}
	if cfg.list || cfg.interactive {
		printList(pl)
	}
	if cfg.list {
		return nil
	}

	spec := cfg.items
	if spec == "" && (cfg.from > 0 || cfg.to > 0) {
		spec = rangeFromTo(cfg.from, cfg.to)
	}
	if cfg.interactive {
		def := spec
		if def == "" {
			def = "tout"
		}
		spec = ask(in, `Vidéos à télécharger (ex. "5-" à partir de la 5e, "3-10", "1,4,7-9")`, def)
		cfg.quality = ask(in, "Qualité max (best, 1080, 720, 480…)", cfg.quality)
		cfg.langs = ask(in, `Langue(s) des sous-titres (ex. "fr" ou "fr,en", "none" = aucun)`, cfg.langs)
		if cfg.langs != "none" && !cfg.burn {
			cfg.burn = strings.HasPrefix(strings.ToLower(ask(in, "Incruster dans l'image au lieu d'une piste activable ? (o/N)", "n")), "o")
		}
	}
	if spec == "tout" {
		spec = ""
	}

	indexes, err := parseRange(spec, len(pl.Entries))
	if err != nil {
		return err
	}
	if indexes, err = filterIndexes(pl, indexes, cfg); err != nil {
		return err
	}
	quality, err := parseQuality(cfg.quality)
	if err != nil {
		return err
	}
	langs := parseLangs(cfg.langs)
	if cfg.burn && len(langs) > 0 {
		if err := checkBurnSupport(r.ffmpeg); err != nil {
			return err
		}
	}

	dir, err := filepath.Abs(cfg.outDir)
	if err != nil {
		return err
	}
	if len(pl.Entries) > 1 {
		dir = filepath.Join(dir, sanitize(pl.Title))
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "ytpl-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)

	fmt.Printf("\n%s\n%d vidéo(s) → %s\nQualité : %s · Sous-titres : %s\n",
		pl.Title, len(indexes), dir, qualityLabel(quality), langsLabel(langs, cfg.burn, cfg.downsub))

	width := len(strconv.Itoa(len(pl.Entries)))
	var failed []string
	for n, idx := range indexes {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		e := pl.Entries[idx-1]
		fmt.Printf("\n[%d/%d] #%d %s\n", n+1, len(indexes), idx, e.Title)
		err := downloadOne(ctx, r, e, downloadJob{
			index: idx, width: width, dir: dir, tmp: tmp, playlist: pl.ID, playlistTitle: pl.Title, channel: pl.channel(),
			langs: langs, quality: quality, cfg: cfg,
		})
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			fmt.Fprintf(os.Stderr, "  ✗ %v\n", err)
			failed = append(failed, fmt.Sprintf("#%d %s : %v", idx, e.Title, err))
		}
	}

	fmt.Printf("\nTerminé : %d/%d réussie(s) dans %s\n", len(indexes)-len(failed), len(indexes), dir)
	if len(failed) > 0 {
		fmt.Println("Échecs :")
		for _, f := range failed {
			fmt.Println("  -", f)
		}
		return fmt.Errorf("%d vidéo(s) en échec", len(failed))
	}
	return nil
}

type downloadJob struct {
	index, width  int
	dir, tmp      string
	playlist      string
	playlistTitle string
	channel       string
	langs         []string
	quality       int
	cfg           *config
}

func downloadOne(ctx context.Context, r *runner, e entry, j downloadJob) error {
	if !j.cfg.force {
		if p, ok := localFile(e.ID); ok {
			fmt.Printf("  ✓ déjà téléchargée : %s\n", p)
			return nil
		}
	}
	infoPath := filepath.Join(j.tmp, e.ID+".info.json")
	pathFile := filepath.Join(j.tmp, e.ID+".path")
	defer os.Remove(infoPath)
	defer os.Remove(pathFile)
	t := newTracker(e, j)
	defer t.close()

	info, err := r.fetchVideo(ctx, e.ID, infoPath)
	if err != nil {
		return err
	}

	if j.cfg.downsub && len(j.langs) > 0 {
		return downloadOneDownsub(ctx, r, e, j, infoPath, pathFile, t)
	}

	var subs []subTrack
	if len(j.langs) > 0 {
		var missing []string
		subs, missing = pickSubs(info, j.langs, j.cfg.auto)
		for _, s := range subs {
			fmt.Printf("  sous-titres %s (%s)\n", s.Key, s.Note)
		}
		if len(missing) > 0 {
			fmt.Printf("  ⚠ pas de sous-titres en %s pour cette vidéo\n", strings.Join(missing, ", "))
		}
	}

	burn := j.cfg.burn && len(subs) > 0
	video, err := r.download(ctx, downloadOpts{
		infoJSON:  infoPath,
		outTmpl:   j.outTemplate(),
		container: j.cfg.container,
		quality:   j.quality,
		subs:      subs,
		embed:     !burn,
		pathFile:  pathFile,
		track:     t,
		videoID:   e.ID,
	})
	if err != nil {
		return err
	}

	if burn {
		srt := subPath(video, subs[0].Key)
		if _, err := os.Stat(srt); err != nil {
			fmt.Println("  ⚠ fichier de sous-titres introuvable, pas d'incrustation")
		} else {
			t.stage("incrustation")
			fmt.Printf("  incrustation des sous-titres %s (ré-encodage)…\n", subs[0].Key)
			if err := burnSubs(ctx, r.ffmpeg, video, srt, j.tmp); err != nil {
				return fmt.Errorf("incrustation : %w", err)
			}
		}
	}
	if !j.cfg.keepSubs {
		for _, s := range subs {
			os.Remove(subPath(video, s.Key))
		}
	}
	return j.finish(e, video)
}

func (j downloadJob) finish(e entry, video string) error {
	rec := indexEntry{Path: video, Title: e.Title, Channel: j.channel, At: time.Now()}
	if j.playlist != "" {
		rec.Playlist, rec.PlaylistTitle, rec.Index = j.playlist, j.playlistTitle, j.index
	}
	if err := recordDownload(e.ID, rec); err != nil {
		fmt.Printf("  ⚠ index non mis à jour : %v\n", err)
	}
	fmt.Printf("  ✓ %s\n", filepath.Base(video))
	return nil
}

func (j downloadJob) outTemplate() string {
	prefix := fmt.Sprintf("%0*d - ", j.width, j.index)
	return filepath.Join(strings.ReplaceAll(j.dir, "%", "%%"), prefix+"%(title)s.%(ext)s")
}

// downloadOneDownsub fetches the video without subtitles, takes the tracks
// from downsub.com, then embeds (or burns) them with ffmpeg.
func downloadOneDownsub(ctx context.Context, r *runner, e entry, j downloadJob, infoPath, pathFile string, t *tracker) error {
	t.stage("sous-titres")
	var picks []dsPick
	info, err := dsFetch(ctx, videoURL(e.ID))
	if err != nil {
		fmt.Printf("  ⚠ %v : vidéo sans sous-titres\n", err)
	} else {
		var missing []string
		picks, missing = dsPickTracks(info, j.langs, j.cfg.auto)
		for _, p := range picks {
			fmt.Printf("  sous-titres %s : %s (%s)\n", p.lang, p.track.Name, p.note)
		}
		if len(missing) > 0 {
			fmt.Printf("  ⚠ pas de sous-titres en %s pour cette vidéo\n", strings.Join(missing, ", "))
		}
	}

	video, err := r.download(ctx, downloadOpts{
		infoJSON:  infoPath,
		outTmpl:   j.outTemplate(),
		container: j.cfg.container,
		quality:   j.quality,
		pathFile:  pathFile,
		track:     t,
		videoID:   e.ID,
	})
	if err != nil {
		return err
	}

	var srts []srtFile
	if len(picks) > 0 {
		t.stage("sous-titres")
	}
	for _, p := range picks {
		dest := subPath(video, p.lang)
		if err := dsDownload(ctx, p, dest); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			fmt.Printf("  ⚠ sous-titres %s : %v\n", p.lang, err)
			continue
		}
		srts = append(srts, srtFile{path: dest, lang: p.lang})
	}
	defer func() {
		if !j.cfg.keepSubs {
			for _, s := range srts {
				os.Remove(s.path)
			}
		}
	}()

	switch {
	case len(srts) == 0:
	case j.cfg.burn:
		t.stage("incrustation")
		fmt.Printf("  incrustation des sous-titres %s (ré-encodage)…\n", srts[0].lang)
		if err := burnSubs(ctx, r.ffmpeg, video, srts[0].path, j.tmp); err != nil {
			return fmt.Errorf("incrustation : %w", err)
		}
	default:
		t.stage("intégration")
		if err := embedSubs(ctx, r.ffmpeg, video, srts); err != nil {
			return fmt.Errorf("intégration des sous-titres : %w", err)
		}
	}
	return j.finish(e, video)
}

type srtFile struct {
	path, lang string
}

func embedSubs(ctx context.Context, ffmpeg, video string, srts []srtFile) error {
	ext := filepath.Ext(video)
	out := strings.TrimSuffix(video, ext) + ".subs" + ext
	args := []string{"-hide_banner", "-loglevel", "error", "-y", "-i", video}
	for _, s := range srts {
		args = append(args, "-i", s.path)
	}
	args = append(args, "-map", "0:v", "-map", "0:a?")
	for i := range srts {
		args = append(args, "-map", strconv.Itoa(i+1))
	}
	codec := "srt"
	if ext == ".mp4" {
		codec = "mov_text"
	}
	args = append(args, "-c", "copy", "-c:s", codec)
	for i, s := range srts {
		args = append(args, fmt.Sprintf("-metadata:s:s:%d", i), "language="+iso639_2(s.lang))
	}
	args = append(args, "-disposition:s:0", "default")
	if ext == ".mp4" {
		args = append(args, "-movflags", "+faststart")
	}
	args = append(args, out)

	cmd := exec.CommandContext(ctx, ffmpeg, args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		os.Remove(out)
		return err
	}
	return os.Rename(out, video)
}

func iso639_2(lang string) string {
	codes := map[string]string{
		"en": "eng", "fr": "fre", "de": "ger", "es": "spa", "it": "ita", "pt": "por",
		"nl": "dut", "ru": "rus", "ja": "jpn", "ko": "kor", "zh": "chi", "ar": "ara",
		"pl": "pol", "tr": "tur", "sv": "swe", "hi": "hin", "id": "ind", "vi": "vie",
	}
	if c, ok := codes[baseLang(lang)]; ok {
		return c
	}
	return lang
}

func burnSubs(ctx context.Context, ffmpeg, video, srt, tmp string) error {
	// The subtitles filter has its own escaping rules; a plain temp path avoids them.
	safeSrt := filepath.Join(tmp, "burn.srt")
	data, err := os.ReadFile(srt)
	if err != nil {
		return err
	}
	if err := os.WriteFile(safeSrt, data, 0o600); err != nil {
		return err
	}
	defer os.Remove(safeSrt)

	ext := filepath.Ext(video)
	out := strings.TrimSuffix(video, ext) + ".burn" + ext
	args := []string{
		"-hide_banner", "-loglevel", "error", "-stats", "-y",
		"-i", video,
		"-map", "0:v:0", "-map", "0:a?",
		"-vf", "subtitles=" + safeSrt,
		"-c:v", "libx264", "-crf", "20", "-preset", "medium",
		"-c:a", "copy",
	}
	if ext == ".mp4" {
		args = append(args, "-movflags", "+faststart")
	}
	args = append(args, out)

	cmd := exec.CommandContext(ctx, ffmpeg, args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		os.Remove(out)
		return err
	}
	return os.Rename(out, video)
}

func checkBurnSupport(ffmpeg string) error {
	out, err := exec.Command(ffmpeg, "-hide_banner", "-filters").Output()
	if err != nil {
		return fmt.Errorf("impossible d'interroger ffmpeg : %w", err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && f[1] == "subtitles" {
			return nil
		}
	}
	return errors.New("-burn : ce ffmpeg n'a pas libass (filtre « subtitles »). " +
		"Installe un ffmpeg complet (ex. brew install ffmpeg-full) et passe-le avec -ffmpeg, " +
		"ou retire -burn pour une piste de sous-titres activable")
}

func newRunner(cfg *config) (*runner, error) {
	ytdlp, err := findBin(cfg.ytdlp, "yt-dlp", "brew install yt-dlp")
	if err != nil {
		return nil, err
	}
	ffmpeg, err := findBin(cfg.ffmpeg, "ffmpeg", "brew install ffmpeg")
	if err != nil {
		return nil, err
	}
	return &runner{ytdlp: ytdlp, ffmpeg: ffmpeg, cookies: cfg.cookies}, nil
}

func findBin(given, name, hint string) (string, error) {
	if given != "" {
		if _, err := os.Stat(given); err != nil {
			return "", fmt.Errorf("%s introuvable : %s", name, given)
		}
		return given, nil
	}
	p, err := exec.LookPath(name)
	if err != nil {
		return "", fmt.Errorf("%s n'est pas installé (%s)", name, hint)
	}
	return p, nil
}

func parseQuality(q string) (int, error) {
	q = strings.ToLower(strings.TrimSpace(q))
	switch q {
	case "", "best", "max":
		return 0, nil
	case "4k", "uhd":
		return 2160, nil
	case "2k", "qhd":
		return 1440, nil
	case "hd":
		return 720, nil
	case "fhd":
		return 1080, nil
	}
	n, err := strconv.Atoi(strings.TrimSuffix(q, "p"))
	if err != nil || n < 144 {
		return 0, fmt.Errorf("qualité %q invalide (best, 4k, 1080, 720, 480…)", q)
	}
	return n, nil
}

func qualityLabel(q int) string {
	if q == 0 {
		return "meilleure dispo"
	}
	return fmt.Sprintf("≤ %dp", q)
}

func parseLangs(s string) []string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" || s == "none" || s == "non" || s == "aucun" {
		return nil
	}
	var out []string
	for _, l := range strings.Split(s, ",") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

func langsLabel(langs []string, burn, downsubLabel bool) string {
	if len(langs) == 0 {
		return "aucun"
	}
	mode := "piste intégrée"
	if downsubLabel {
		mode += ", via downsub"
	}
	if burn {
		mode = "incrustés (" + langs[0] + ")"
	}
	return strings.Join(langs, ", ") + " · " + mode
}

// filterIndexes narrows the range to -ids, then to what TubeShelf has not
// checked yet for -unwatched and -next.
func filterIndexes(pl *playlist, indexes []int, cfg *config) ([]int, error) {
	if cfg.ids != "" {
		want := map[string]bool{}
		for _, id := range strings.Split(cfg.ids, ",") {
			if id = strings.TrimSpace(id); id != "" {
				want[id] = true
			}
		}
		indexes = slices.DeleteFunc(indexes, func(i int) bool { return !want[pl.Entries[i-1].ID] })
		if len(indexes) == 0 {
			return nil, errors.New("aucune des vidéos de -ids n'est dans cette playlist")
		}
	}
	if !cfg.unwatched && cfg.next == 0 {
		return indexes, nil
	}
	watched, ok := shelfWatched(pl.ID)
	if !ok {
		return nil, errors.New("cette playlist n'est pas suivie dans TubeShelf : -next/-unwatched ne savent pas ce qui a été vu")
	}
	indexes = slices.DeleteFunc(indexes, func(i int) bool { return watched[pl.Entries[i-1].ID] })
	if cfg.next > 0 && len(indexes) > cfg.next {
		indexes = indexes[:cfg.next]
	}
	if len(indexes) == 0 {
		return nil, errors.New("tout est déjà coché dans TubeShelf")
	}
	return indexes, nil
}

func rangeFromTo(from, to int) string {
	a, b := "", ""
	if from > 0 {
		a = strconv.Itoa(from)
	}
	if to > 0 {
		b = strconv.Itoa(to)
	}
	return a + "-" + b
}

func printList(pl *playlist) {
	fmt.Printf("\n%s (%d vidéos)\n", pl.Title, len(pl.Entries))
	width := len(strconv.Itoa(len(pl.Entries)))
	for i, e := range pl.Entries {
		fmt.Printf("  %*d. %s%s\n", width, i+1, e.Title, durationLabel(e.Duration))
	}
	fmt.Println()
}

func durationLabel(d float64) string {
	if d <= 0 {
		return ""
	}
	s := int(d)
	if s >= 3600 {
		return fmt.Sprintf(" (%d:%02d:%02d)", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf(" (%d:%02d)", s/60, s%60)
}

func ask(in *bufio.Reader, prompt, def string) string {
	if def != "" {
		fmt.Printf("%s [%s] : ", prompt, def)
	} else {
		fmt.Printf("%s : ", prompt)
	}
	line, _ := in.ReadString('\n')
	if line = strings.TrimSpace(line); line == "" {
		return def
	}
	return line
}

func sanitize(name string) string {
	r := strings.NewReplacer("/", "-", "\\", "-", ":", " -", "\x00", "")
	name = strings.TrimSpace(r.Replace(name))
	name = strings.Trim(name, ".")
	if name == "" {
		return "playlist"
	}
	if r := []rune(name); len(r) > 150 {
		name = strings.TrimSpace(string(r[:150]))
	}
	return name
}

func isTerminal() bool {
	fi, err := os.Stdin.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}
