# From a link: an Antresol addon

[Русский](README.ru.md)

Paste a link to a video into **Search** in
[Antresol](https://antresol-app.github.io/antresol/), pick a quality, and the
server saves the video to the movie library.

## What it does

- A link in Search becomes a card with the video's picture, title, channel and
  length, its qualities with estimated sizes, and **Download**. Any other text
  shows nothing.
- The card shows the progress, lets you cancel, and gets **Open** once the
  video is in the library.
- The page **Downloads from links** lists what is in progress, what failed and
  what is done. While something is queued or downloading, their number stands
  beside the app's navigation. Administrators open the page from
  **Settings → Server**, group **Downloads & Sources**; everyone else who may
  use the addon, from the profile menu.
- The iPhone, iPad and Android apps show the same search card in versions that
  support search cards from extensions. The TV apps do not.

## Install

The addon needs Antresol server 0.8.37 or newer. Releases are built for
linux/amd64, linux/arm64 and darwin/arm64.

In Antresol: **Settings → Server → Extensions → Add Extension**, paste
`https://github.com/antresol-app/antresol-addon-weblink`, **Check**,
**Install**.

## Who can use it

Administrators, and adult profiles without an age limit. Kid profiles and
profiles with an age limit get no card, no page and no number, and the server
side of the addon refuses their requests.

Each profile sees its own downloads on the page; an administrator sees
everyone's. A downloaded video has no age rating, so the server also hides it
from kid profiles and profiles with an age limit.

## Accepted links

A link to one video of the supported site, as the browser's address bar or the
site's **Share** button gives it (in the manner of
`https://example.com/video/<id>`), with `https://`, `http://` or neither. A
broadcast that has ended is a video too. The text must be the link and nothing
else. Other parameters are ignored, a playlist's among them: only the one video
is saved. For any other text, Search shows no card.

The download tool never receives the pasted text. The addon takes the video's id
out of it and builds the address itself.

## Qualities

The rows are those of 2160p, 1440p, 1080p, 720p, 480p and 360p that the video
has. A video with none of them gets one row, 240p or 144p. A quality carries the
name it is usually known by, whatever the picture's shape: a vertical video of
1080×1920 and a wide one of 1920×800 are both 1080p. **1080p** is
preselected; without it, the best quality below it.

- Up to 1080p the addon takes H.264 with AAC sound in MP4, which plays without
  conversion nearly everywhere.
- Above 1080p, or where there is no H.264, it takes AV1, else VP9, with AAC
  sound. Such rows say **the server may transcode it while you watch**, as do
  HDR pictures and videos without AAC sound.

The sound is the original track. The video is never re-encoded while
downloading: the picture and the sound are only put together. If the chosen
quality is gone when the download starts, the best one below it is taken.

## Where files go

In the server's movies folder:

```
Weblink/<Title> [<id>]/
  <Title> [<id>].mp4
  <Title> [<id>].nfo
  poster.jpg
  fanart.jpg
```

An unfinished download is in `Weblink/.incoming/<id>/`, which the library does
not scan. The finished folder is moved into place and added to the library under
the reference `link:<id>`.

The `.nfo` holds:

| Field | Value |
| --- | --- |
| `title` | the video's title |
| `plot` | the channel and the upload date in the first line, then the description (up to 5000 characters) |
| `premiered` | the upload date |
| `genre` | `From a link` on a server set to English, `По ссылке` on a Russian one |
| `lockdata` | `true`: the server keeps this title, text and pictures and does not match the video to a film |

`poster.jpg` is 2:3: the whole thumbnail over a blurred copy of itself, made
with ffmpeg. `fanart.jpg` is the thumbnail. A video wider than 3:2 may come with
a 4:3 thumbnail that has black bars above and below: ffmpeg cuts it to 16:9 for
both pictures. A picture that cannot be had is left out.

In file names, characters a file system refuses are replaced, a long title is
shortened, and the word `sample` is written `sam-ple` (the library skips files
named as samples). The title inside the `.nfo` keeps its words.

Removing the addon leaves the files and the library entries.

## Queue

- One download at a time; the others wait their turn. Downloads run at the
  lowest priority (`nice`, and `ionice` where there is one).
- A download starts only if the movies disk has free room for twice the video's
  estimated size, less what is downloaded already, plus 2 GiB.
- A download without progress for 5 minutes is stopped.
- The queue survives restarts and updates of the server and of the addon, and
  partial files are resumed.
- Whoever started a download, or an administrator, can cancel it; its partial
  files are removed. A video that is already being added to the library cannot
  be cancelled.
- A failed download shows why and offers **Try again**. Its partial files are
  kept for 7 days and then removed (if another download is running at that
  moment, after it has ended); after a failure for lack of space they are
  removed at once.
- A video the library already has is not downloaded again, and one that is in
  the queue shows its progress. A video file still lying in its folder is added
  to the library instead of being downloaded.
- The addon never creates the movies folder itself, and does not write where
  its disk seems to be missing. A download fails, and says why, when the folder
  is not set or not there. With the first video it publishes, the addon puts a
  hidden file with a random id, `Weblink/.disk-id`, into the movies folder and
  remembers the id. From then on a download needs that file there with that id:
  a disk that is not mounted leaves an empty folder without it. Until that first
  video, a movies folder with nothing at all in it is refused.
- Beside it the addon keeps an empty file, `Weblink/.incoming/keep`. Without it
  the server would move the whole `Weblink` folder, the id with it, to the trash
  when you delete the only video there with its files. Leave both files in place;
  a missing `keep` is made again.
- To go on with a folder that lacks `Weblink/.disk-id`, delete the file
  `disk-id` in the addon's data folder (`addons/weblink/data/` in the server's
  data folder) and try again: the next published video marks the folder anew. A
  movies folder that is still empty needs a file or a folder in it first. This is
  needed after you replaced the disk or moved the folder without copying
  `Weblink/.disk-id`, or removed the `Weblink` folder yourself.

## What it does not do

- playlists and channels;
- audio only;
- videos that need a sign-in (private, members-only, age-restricted);
- live streams that are running, have not started, or have just ended and are
  still being processed by the site;
- subtitles;
- a choice of audio track;
- other sites;
- replacing the quality of a downloaded video (delete the video and its files
  first);
- entering a link on a TV.

## Downloader tools

Each release archive carries two programs beside the addon, in the versions
pinned in `tools/tools.lock` and checked against their sha256 when the release
is built:

- the standalone [yt-dlp](https://github.com/yt-dlp/yt-dlp), which does the
  downloading;
- [Deno](https://deno.com/), which yt-dlp needs to run the site's scripts.

The site changes often, and old versions of yt-dlp stop working. So the addon
keeps a copy of yt-dlp in its data folder and runs `yt-dlp -U` on it when it
starts and once a day. **That updated copy runs with the addon's rights and is
not covered by the sha256 pin**: it is whatever yt-dlp's own updater fetched. If
the copy does not run, the shipped one is used. Deno is pinned and changes only
with a release of the addon.

The server needs to reach the site, and GitHub for the updates. ffmpeg is the
server's own.

## Settings

There is nothing to set up in the app. For other builds of the tools, set these
in the server's environment and restart it. Each takes a file path or the name
of a program on `PATH`.

| Variable | What |
| --- | --- |
| `ANTRESOL_WEBLINK_YTDLP` | yt-dlp in place of the shipped one: the daily copy is made from it and falls back to it. A working copy that is not older than it stays in use |
| `ANTRESOL_WEBLINK_DENO` | Deno (2.3 or newer) in place of the shipped one |
| `ANTRESOL_WEBLINK_FFMPEG` | ffmpeg in place of the server's |

## Your responsibility

You are responsible for following the site's terms of use and for having the
rights to what you download.

## Build

Needs Go, Node.js (the version in the core's `.nvmrc`), `curl`, `unzip` and a
checkout of the [Antresol core](https://github.com/antresol-app/antresol) whose
`web/` has run `npm ci`.

```sh
make test                              # go vet and the Go tests
make test-web                          # the web part's tests
make local ANTRESOL_CORE=../antresol   # dist-local/weblink/, for this machine
```

The Go tests need no download tool, Deno, ffmpeg or network (tests that need
ffmpeg are skipped without it), and the web tests need no core checkout. The web
part builds on the SDK package `@antresol/addon-sdk`: `make` packs it from the
checkout `ANTRESOL_CORE`, or takes a packed one from
`ANTRESOL_ADDON_SDK=<file.tgz>`.

To try a local build, start a development server with
`VAULT_ADDONS_DEV=<this repository>/dist-local` and add the extension
`local:weblink`. `make local` downloads the pinned tools once;
`YTDLP_BIN=<file>` and `DENO_BIN=<file>` pack your own files instead.

Releases are built by this repository's CI: a tag `v<version>`, the version in
`antresol-addon.json`, runs `.github/workflows/release.yml`, which publishes the
release with the text of `NOTES.md`. The core at tag `v<minCore>` must read
`lockdata`.

## Moving the tool pins

1. In `tools/tools.lock`, set `YTDLP_VERSION` or `DENO_VERSION` and the sha256
   of the asset for every platform. yt-dlp lists them in the release's
   `SHA2-256SUMS`; Deno publishes a `.sha256sum` file beside each asset.
2. Replace the licence texts in `tools/licenses/` with those of the new
   release's tag (yt-dlp: `LICENSE` and `THIRD_PARTY_LICENSES.txt`; Deno:
   `LICENSE.md`) and update the versions and addresses in
   `tools/licenses/NOTICE`.
3. Run `make test` (every platform has one sha256, Deno is 2.3 or newer) and
   `make local` (the asset for this machine matches; CI's build checks those of
   all platforms).
4. Raise the version in `antresol-addon.json` and write `NOTES.md`.

## Third-party licences

The release archives include these programs as their projects publish them.
Every platform archive carries their licence texts and a `NOTICE` with the
addresses of the exact versions' sources in `licenses/` (here:
`tools/licenses/`).

- yt-dlp: [Unlicense](https://github.com/yt-dlp/yt-dlp/blob/master/LICENSE).
  Its standalone binaries bundle components under their own licences, GPLv3+
  code among them; see
  [THIRD_PARTY_LICENSES.txt](https://github.com/yt-dlp/yt-dlp/blob/master/THIRD_PARTY_LICENSES.txt).
  Source: [yt-dlp releases](https://github.com/yt-dlp/yt-dlp/releases).
- Deno: [MIT](https://github.com/denoland/deno/blob/main/LICENSE.md). Source:
  [Deno releases](https://github.com/denoland/deno/releases).

## Licence

Licence: AGPL-3.0-or-later

The GNU Affero General Public License, version 3 or later (see `LICENSE`).
