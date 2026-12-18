# ytpl

A Go command-line tool that downloads a YouTube playlist, or part of one, and embeds subtitles in the language you pick into each video.

It uses [yt-dlp](https://github.com/yt-dlp/yt-dlp) to download and ffmpeg to put the video, audio and subtitles together. The messages and prompts are in French.

## Requirements

```sh
brew install yt-dlp ffmpeg deno
```

## Install

```sh
go build -o ~/.local/bin/ytpl .
```

## Usage

Quote the URL, or zsh will try to expand `?` and `&`.

```sh
# list the videos with their numbers
ytpl -list "https://www.youtube.com/playlist?list=PL..."

# everything from video 5 on, English subtitles
ytpl -from 5 -lang en "https://www.youtube.com/playlist?list=PL..."

# videos 3 to 10, 720p at most, English and French subtitles
ytpl -from 3 -to 10 -q 720 -lang en,fr "https://..."

# any selection
ytpl -items "1,4,8-" -q 1080 "https://..."

# interactive: shows the list, then asks for the range, quality and language
ytpl -i

# from TubeShelf: the next 6 videos not checked as watched yet
ytpl -shelf objective -next 6
```

| Flag | What it does | Default |
|---|---|---|
| `-from N` / `-to N` | first / last video, inclusive | whole playlist |
| `-items` | `"3-10"`, `"5-"`, `"-4"`, `"1,3,7-9"` | |
| `-ids` | only these videos (YouTube IDs, comma separated) | |
| `-shelf` | take the playlist from TubeShelf by name instead of a URL | |
| `-next N` / `-unwatched` | the next N / all videos not checked in TubeShelf | |
| `-force` | download again a video already on disk | |
| `-lang` | subtitle language(s), `none` for no subtitles | `en` |
| `-q` | max quality: `best`, `4k`, `1440`, `1080`, `720`, `480`… | `best` |
| `-format` | `mp4` or `mkv` | `mp4` |
| `-o` | output folder, a subfolder named after the playlist goes in it | `~/Movies` |
| `-auto` | fall back to YouTube's auto-generated or auto-translated subtitles when there are no manual ones | `true` |
| `-burn` | burn the subtitles into the picture (re-encodes, needs ffmpeg with libass) | toggleable track |
| `-downsub` | get subtitles from downsub.com instead of YouTube | |
| `-keep-subs` | keep the `.srt` files next to the videos | |
| `-cookies` | use a browser's cookies (`chrome`, `firefox`, `safari`…) for private or age-restricted videos | |

Files are numbered by their position in the playlist (`05 - Title.mp4`). ytpl skips videos it already downloaded, so you can run the same command again after a cut.

## Config and TubeShelf

Set your own defaults in `~/Library/Application Support/ytpl/config.json`:

```json
{ "out": "~/Movies", "q": "1080", "lang": "en", "downsub": true }
```

ytpl records each downloaded video in `index.json` in the same folder, and the progress of running downloads in `progress/`. [TubeShelf](https://github.com/korastrip/tubeshelf) reads both. Next to each video it shows a button that plays the file if it's on the Mac and downloads it with ytpl otherwise, and its Downloads page shows every download in progress, whether it started from the terminal, the app or its MCP server.

## Subtitles

For each language, ytpl takes the manual subtitles if the video has them, and YouTube's auto-generated ones otherwise, auto-translated when the video is in another language. YouTube often rate-limits auto-translations with a 429 error. When that happens the video still downloads, without that track.

With `-downsub`, subtitles come from downsub.com, which does the translation on its side. ytpl waits its turn in the site's queue, so count a few extra seconds per translated track. This relies on the site's internal API and will break if downsub changes it.
