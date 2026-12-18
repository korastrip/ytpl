# ytpl

CLI en Go qui télécharge une playlist YouTube (ou une partie), avec les sous-titres de la langue choisie intégrés aux vidéos.

Il s'appuie sur [yt-dlp](https://github.com/yt-dlp/yt-dlp) pour le téléchargement et sur ffmpeg pour l'assemblage.

## Prérequis

```sh
brew install yt-dlp ffmpeg deno
```

## Installation

```sh
go build -o ~/.local/bin/ytpl .
```

## Utilisation

Mets toujours l'URL entre guillemets (zsh interprète `?` et `&`).

```sh
# voir les vidéos numérotées
ytpl -list "https://www.youtube.com/playlist?list=PL..."

# tout télécharger à partir de la 5e vidéo, sous-titres anglais
ytpl -from 5 -lang en "https://www.youtube.com/playlist?list=PL..."

# vidéos 3 à 10 en 720p max, sous-titres en + fr
ytpl -from 3 -to 10 -q 720 -lang en,fr "https://..."

# sélection libre
ytpl -items "1,4,8-" -q 1080 "https://..."

# mode interactif : liste, puis questions (plage, qualité, langue)
ytpl -i

# depuis TubeShelf : les 6 prochaines vidéos pas encore cochées
ytpl -shelf objective -next 6
```

| Option | Rôle | Défaut |
|---|---|---|
| `-from N` / `-to N` | première / dernière vidéo (incluse) | toute la playlist |
| `-items` | `"3-10"`, `"5-"`, `"-4"`, `"1,3,7-9"` | |
| `-ids` | seulement ces vidéos (IDs YouTube) | |
| `-shelf` | prendre la playlist dans TubeShelf par son nom | |
| `-next N` / `-unwatched` | les N prochaines / toutes les vidéos pas cochées dans TubeShelf | |
| `-force` | re-télécharger une vidéo déjà sur le disque | |
| `-lang` | langue(s) des sous-titres, `none` pour aucun | `en` |
| `-q` | qualité max : `best`, `4k`, `1440`, `1080`, `720`, `480`… | `best` |
| `-format` | `mp4` ou `mkv` | `mp4` |
| `-o` | dossier de sortie (un sous-dossier au nom de la playlist y est créé) | `~/Movies` |
| `-auto` | utiliser les sous-titres auto-générés ou auto-traduits s'il n'y en a pas de manuels | `true` |
| `-burn` | incruster les sous-titres dans l'image (ré-encodage, ffmpeg avec libass requis) | piste activable |
| `-downsub` | prendre les sous-titres sur downsub.com plutôt que directement sur YouTube | |
| `-keep-subs` | garder aussi les `.srt` | |
| `-cookies` | cookies d'un navigateur (`chrome`, `firefox`, `safari`…) | |

Les fichiers sont numérotés selon leur position dans la playlist (`05 - Titre.mp4`). Une vidéo déjà téléchargée est sautée, donc on peut relancer la commande après une coupure.

## Config et TubeShelf

Les valeurs par défaut des options se règlent dans `~/Library/Application Support/ytpl/config.json` :

```json
{ "out": "~/Movies", "q": "1080", "lang": "en", "downsub": true }
```

ytpl note chaque vidéo téléchargée dans `index.json`, dans le même dossier, et la progression de celles en cours dans `progress/`. TubeShelf lit cet index : à côté de chaque vidéo, un bouton la lit depuis le Mac si elle y est, et sinon la télécharge avec ytpl. Le serveur MCP de TubeShelf a un outil `download_video`, réservé aux vidéos YouTube. La page « Téléchargées » de TubeShelf montre où en sont les téléchargements, d'où qu'ils viennent (terminal, app ou MCP), et les vidéos déjà sur le Mac.

Pour chaque langue, ytpl prend les sous-titres manuels s'il y en a, et sinon ceux générés par YouTube (avec traduction automatique si la vidéo est dans une autre langue). YouTube limite souvent les traductions automatiques (erreur 429) : dans ce cas la vidéo se télécharge quand même, sans cette piste. Avec `-downsub`, les sous-titres viennent de downsub.com, qui fait la traduction de son côté. ytpl respecte la file d'attente du site, donc compte quelques secondes de plus par piste traduite. Comme cette option s'appuie sur l'API interne du site, elle peut casser si downsub change son code.
