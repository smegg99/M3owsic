# M3owsic guide

[Interface](#interface) | [Playlists](#playlists) | [Premium](#youtube-premium) |
[Genres](#genres) | [Mixes](#mixes) | [Volume](#volume) | [Export](#export) |
[Background sync](#background-sync) | [Scripts and agents](#scripts-and-agents) |
[Configuration](#configuration)

## Interface

`m3owsic` opens it. The bottom line shows the keys that work in the current tab, and `?` shows
all of them. It needs a terminal of at least 60x16 characters. From 92 columns on, it also shows
the details and the cover of the selected row. Terminals that can show images, such as kitty and
Konsole, show the real cover, and others show colored blocks.

Long work never blocks the interface. A sync, a genre suggestion, checks of different genres,
several AI mixes, an export and a volume change can all run at the same time. With two or more,
each one gets a line with its progress above the bottom line. Work that changes the same files
waits for its turn. A finished mix opens as soon as no other dialog is open.

`m3owsic <command> --help` explains every command. `--lang pl` or the variable
`M3OWSIC_LANG=pl` switches to Polish.

## Playlists

All playlists download side by side, and one that you add during a sync joins it. Every finished
song stays when you stop the program, and the next sync goes on from there.

| What happens | What M3owsic does |
|---|---|
| You remove a song from your playlists on YouTube | moves the file to a trash folder for 30 days (`trash_days`) |
| YouTube takes a song down | keeps the file |
| You delete a file yourself | does not download it again |
| You remove a playlist from M3owsic | asks what to do with the songs that are in no other list: keep, trash or delete |

```sh
m3owsic remove "My Playlist" --delete-songs   # or --trash-songs, or --keep-songs
m3owsic rename "My Playlist" "Driving"        # only on this computer
m3owsic restore "insomnia"                    # from the trash
m3owsic status --missing                      # songs that YouTube no longer has
```

**Duplicates.** Songs are compared with audio fingerprints. When two uploads are clearly the same
recording, one file stays and every playlist uses it. When M3owsic is not sure, it keeps both and
asks in the tab To do, or with `m3owsic dupes`.

**Mixes, albums and other long recordings** stay out of the tab Songs, the genres, shuffle and
AI mixes. Their playlist still has them. In the tab Songs, `v` shows them, `t` corrects what a
recording is, and `d` removes the selected ones. Claude judges recordings of 6 minutes or more by
title, channel and length. Without Claude, everything from 12 minutes counts as long.
`long_recordings: show` in the config treats them like songs.

**Files.** Songs keep the audio that YouTube sent, without conversion. Covers from YouTube have at
most 720x720 pixels. The playlist files use relative paths, so the folder also works on a phone
when a tool such as Syncthing copies it.

## YouTube Premium

| | Without signing in | With Premium |
|---|---|---|
| Sound | about 130 kbps | about 256 kbps where YouTube has it |
| Songs at the same time | 1, with pauses | 3, or up to 8 with `download.parallel` |

Choose the browser in which you use YouTube Music with `b` in the tab To do, or with a command:

```sh
m3owsic login            # asks
m3owsic login firefox
m3owsic upgrade          # replaces songs that were downloaded without Premium
```

At every sync, yt-dlp reads the cookies of this one browser profile, so the login works while you
are signed in there. M3owsic does not store or change them. When the login stops working, M3owsic
stops downloading and tells you. It never switches to lower quality by itself.

A browser on another computer works through a cookies.txt export that only you can read:
`premium: {cookies: ~/cookies.txt}`. YouTube often ends the login of such a file soon.

Automatic downloads can get an account blocked by YouTube, and more parallel downloads raise that
risk.

## Genres

Genres, AI mixes and unclear song names need the Claude API, which is paid. Sign in with
`ant auth login`, or put a key in the config.

In the tab Genres, `n` asks Claude for a list. You choose the model and see the price before
anything is sent. When the list is there, M3owsic asks whether to save it, look at it first or keep
your old genres. While you look at it, you can rename (`r`), merge (`m`), add (`a`) and remove (`d`)
genres, and `enter` saves.

With "automatic", every style that has enough songs becomes a genre of its own, so a library with a
lot of Memphis Rap gets a Memphis Rap list. A song with Phonk and Memphis Rap has the narrower one as
its main genre and is in both lists.

A new list of songs that Claude already knows is paid too, but it is one question: for 1800 songs it
cost 0.02 USD with Sonnet and 0.21 USD with Fable. Sonnet is enough for it, also when Fable described
the songs.

| Model | Main genre right for well-known songs | 275 songs cost about |
|---|---|---|
| Haiku | 21 to 24 of 28 | 0.03 USD |
| Sonnet, the default | 27 of 28 | 0.25 USD |
| Opus | 28 of 28 | 0.52 USD (estimate) |
| Fable | not measured | 1.05 USD (estimate) |

You pay once per song and model, because the answers are stored. `c` asks a better model again
about the uncertain songs, about a genre, a playlist or the selected songs, or about all of them.

`g` on a song sets its genre. The closest genres of your list are on top. M3owsic never changes a
genre that you set yourself.

```sh
m3owsic sweep         # shows the price and a suggestion, saves nothing
m3owsic sweep --yes   # saves exactly that suggestion
m3owsic review        # songs that need a genre, with the closest ones
m3owsic recheck --model claude-fable-5-2
m3owsic edit "insomnia" --genre "Color Bass" --secondary "Future Bass"
```

Claude cannot hear the songs. It sees the artist, title, album, channel and tags. So genres, mood,
energy and vocals are estimates, and songs by small artists are often guesses. A guess gets no genre:
the song waits in To do, with the closest genres on top. `genres.review_below` sets how sure Claude
must be, 0.4 by default. Only the tempo is measured, on your computer, and it can be half or double
of what you count.

## Mixes

`m` in the tab Playlists, or this command:

```sh
m3owsic mix "calm evening, no vocals"
m3owsic mix "happy songs for a road trip" --save "Road Trip" --no-play
```

Claude picks from your library by artist, genre, mood, energy, tempo, vocals and what a song is
good for. A mix plays once unless you save it. Mixes with fixed rules need no Claude after the
genres are saved, see [Configuration](#configuration).

## Volume

Songs from YouTube differ a lot in loudness. `o`, or this command, makes them equally loud:

```sh
m3owsic volume balanced   # off, loud, balanced or quiet
```

Each song is measured once on your computer. Only a number in the file changes, so no sound is
converted and `off` brings the old volume back. A quiet song gets louder only as far as it does not
distort. Players apply the number in Opus files by themselves (tested with mpv and VLC). For AAC
and MP3 it is a ReplayGain tag, which you have to turn on in the player.

## Export

An export copies playlists as plain folders to a USB drive, a car or an old player, and converts
them if you want. Set a target in the config, then press `x` in the tab Playlists or run:

```sh
m3owsic export car --dry-run
m3owsic export car
```

Only songs that changed are copied again, and only files that M3owsic wrote are changed or deleted.
Check that the drive is mounted first: an empty mount folder looks like an empty drive.

## Background sync

```sh
m3owsic service install
```

A systemd timer of your user then syncs every 30 minutes while you are logged in. Run the command
again after you change `sync_every`. Notifications can be turned off under `alerts`.

## Scripts and agents

No command needs a person. `--json` prints the result on standard output, all messages go to
standard error, and each question has a flag that answers it. Without a terminal, `m3owsic` prints
its help. The exit code is 0 for success, 1 when the work failed and 2 for wrong usage.

```sh
m3owsic mix "calm, for reading" --count 20 --save "Reading" --json
```

Commands can run at the same time. While one waits for YouTube or Claude, others can change the
library. A command that cannot get the library within 3 seconds ends with exit code 1.

## Configuration

The file is `~/.config/m3owsic/config.yaml`. Every setting has a default, and
[schema.cue](internal/config/schema.cue) lists them all. An example:

```yaml
library: ~/Music/M3owsic
playlists:
  - name: Night Songs
    url: https://music.youtube.com/playlist?list=PLxxxxxxxxxxxxxxxx

sync_every: 2h

genres:
  count: 20          # at most this many, 0 lets the library decide
  detail: specific   # broad, balanced or specific

volume:
  level: loud
  loud: -9           # LUFS, closer to 0 is louder

player:
  command: [mpv, --no-video, "{playlist}"]   # without it, the default app opens

mixes:
  Night Drive:
    genres: [Color Bass, Melodic Dubstep]
    moods: [dark, dreamy]
    energy: 2-4
    vocals: [none, samples]   # none, samples or sung
    good_for: [driving]       # focus, relax, sleep, party, workout, gaming or driving
    added_within: 90d

export:
  car:
    path: /run/media/me/CAR
    format: mp3      # original, opus, aac or mp3
    include: [Night Songs, Night Drive]
    max_size: 8GB

alerts:
  new_songs: false
```

An API key goes under `claude: {api_key: ...}`, in a file that only you can read. A key that only
your shell sets as `ANTHROPIC_API_KEY` works for commands you type, but the background sync does
not see it.
