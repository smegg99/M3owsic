<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/m3owsic.svg">
    <img src="assets/m3owsic-light.svg" alt="M3owsic" width="300">
  </picture>
</h1>

<p align="center">
  Keep YouTube Music playlists as files, sorted by genre, for the player you already use.
</p>

<p align="center">
  <a href="assets/demo.mp4">
    <img src="assets/demo.webp" alt="Adding two playlists, sorting the songs by genre and playing a mix with M3owsic" width="860">
  </a>
</p>

<p align="center">
  <a href="assets/demo.mp4"><b>Watch the demo (MP4, 1:19)</b></a>
</p>

## Add a playlist

Paste the link of a playlist. M3owsic downloads what is new in the best sound that YouTube offers,
never converts it, and writes the cover, artist, title and genre into each file. After that, one key
or a background timer keeps the files in step with the playlist.

Songs are compared by how they sound. The same recording from two uploads becomes one file, remixes
and live versions stay separate, and unsure cases wait in a list for you.

Claude can sort the library into genres that fit it and pick songs for a mix such as
`sneaky, no vocals`. The price of the genres is shown first. Everything else works without Claude.

The result is a normal folder with playlist files:

```
~/Music/M3owsic/
  Library/<artist>/<title>.opus
  Playlists/<playlist>.m3u8
  Genres/<genre>.m3u8
  Mixes/<mix>.m3u8
```

## Install

M3owsic runs on Linux. Building it needs Go 1.27 and `just`. Running it needs `yt-dlp` in a recent
version, `deno`, `ffmpeg` and `fpcalc`:

| System | Packages |
|---|---|
| Arch | `yt-dlp deno ffmpeg chromaprint` |
| Debian | `ffmpeg libchromaprint-tools`, with [yt-dlp](https://github.com/yt-dlp/yt-dlp/wiki/Installation) and [deno](https://docs.deno.com/runtime/getting_started/installation/) from their own pages |

```sh
just install      # builds it and copies it to ~/.local/bin/m3owsic
m3owsic doctor    # checks the programs above
```

## Use

```sh
m3owsic
```

The first start asks where your music goes and whether to use Premium. Then press `2` and `a`, and paste a link. The playlist
must be public or unlisted, unless you sign in with Premium.

| Tab | What you do there |
|---|---|
| Songs | search, play, fix names and genres |
| Playlists | add, play, shuffle, rename, export and remove playlists, `m` for an AI mix |
| Genres | `n` asks Claude for a list of genres, `enter` opens one |
| To do | songs with an unsure genre, possible duplicates, problems |

`s` syncs, `o` makes all songs equally loud, and `?` shows every key. A sync, genre checks, mixes and
an export can run at the same time. The interface is in English and Polish.

Every action except changing the genre list is also a command, with `--json` for scripts and agents:

```sh
m3owsic add "https://music.youtube.com/playlist?list=..."
m3owsic sync
m3owsic mix "calm evening, no vocals"
m3owsic export car
```

[GUIDE.md](GUIDE.md) covers Premium, genres, mixes, volume, export and settings.

> Downloading from YouTube breaks its terms of service, and automatic downloads can get an account
> blocked. Use M3owsic for music that you are allowed to copy, at your own risk.
> Although, you should probably not give a damn about that, because YouTube Music is a terrible service.

## License

[MIT](LICENSE). The music in the demo is by Kevin MacLeod ([incompetech.com](https://incompetech.com)),
licensed under [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/).
