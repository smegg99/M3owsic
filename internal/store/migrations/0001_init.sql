-- internal/store/migrations/0001_init.sql

-- +goose Up
CREATE TABLE tracks (
    id          INTEGER PRIMARY KEY,
    artist      TEXT NOT NULL,
    title       TEXT NOT NULL,
    album       TEXT NOT NULL,
    released    TEXT NOT NULL,
    duration_ms INTEGER NOT NULL,
    path        TEXT NOT NULL UNIQUE,
    codec       TEXT NOT NULL,
    bitrate     INTEGER NOT NULL,
    fingerprint BLOB NOT NULL,
    size        INTEGER NOT NULL,
    mod_time    INTEGER NOT NULL,
    state       TEXT NOT NULL CHECK (state IN ('active', 'trashed', 'unwanted', 'duplicate')),
    state_at    INTEGER NOT NULL,
    -- 0 unless state is duplicate
    duplicate_of INTEGER NOT NULL,
    added_at    INTEGER NOT NULL,
    names       TEXT NOT NULL CHECK (names IN ('rule', 'final', 'locked')),
    genres      TEXT NOT NULL,
    mood        TEXT NOT NULL,
    energy      INTEGER NOT NULL,
    vocals      TEXT NOT NULL,
    good_for    TEXT NOT NULL,
    confidence  REAL NOT NULL,
    genre_state TEXT NOT NULL CHECK (genre_state IN ('none', 'auto', 'review', 'locked')),
    -- 0 before it was measured, -1 without a steady beat
    tempo       INTEGER NOT NULL,
    -- empty for a recording that nobody looked at, because it is short
    kind        TEXT NOT NULL CHECK (kind IN ('', 'song', 'mix', 'album', 'sound', 'talk')),
    -- LUFS and dB of the sound itself, loudness is 0 before it was measured
    loudness    REAL NOT NULL,
    peak        REAL NOT NULL,
    -- dB, what the file tells players to change
    gain        REAL NOT NULL
) STRICT;

CREATE TABLE sources (
    video_id TEXT PRIMARY KEY,
    track_id INTEGER NOT NULL UNIQUE REFERENCES tracks (id) ON DELETE CASCADE,
    album    INTEGER NOT NULL,
    gone     INTEGER NOT NULL,
    title    TEXT NOT NULL,
    channel  TEXT NOT NULL,
    tags     TEXT NOT NULL
) STRICT;

CREATE TABLE playlists (
    id    TEXT PRIMARY KEY,
    name  TEXT NOT NULL,
    state TEXT NOT NULL CHECK (state IN ('tracked', 'dropped', 'kept'))
) STRICT;

-- video_id has no reference: an entry can wait for a download that failed.
CREATE TABLE entries (
    playlist_id TEXT NOT NULL REFERENCES playlists (id) ON DELETE CASCADE,
    position    INTEGER NOT NULL,
    video_id    TEXT NOT NULL,
    PRIMARY KEY (playlist_id, position)
) STRICT;

-- a and b are video IDs without a reference: a verdict outlives the tracks.
CREATE TABLE pairs (
    a       TEXT NOT NULL,
    b       TEXT NOT NULL,
    score   REAL NOT NULL,
    verdict TEXT NOT NULL CHECK (verdict IN ('uncertain', 'same', 'different')),
    PRIMARY KEY (a, b),
    CHECK (a < b)
) STRICT;

-- Library paths that a run is writing or about to delete.
CREATE TABLE leftovers (
    path  TEXT PRIMARY KEY,
    size  INTEGER NOT NULL,
    -- JSON of the track that a replaced file belongs to, or null
    track TEXT NOT NULL
) STRICT;

-- Videos that could not be downloaded.
CREATE TABLE attempts (
    video_id TEXT PRIMARY KEY,
    title    TEXT NOT NULL,
    times    INTEGER NOT NULL,
    last     INTEGER NOT NULL
) STRICT;

-- What Claude thinks about a song, kept so that a new grouping asks for no song twice.
CREATE TABLE descriptions (
    track_id   INTEGER PRIMARY KEY REFERENCES tracks (id) ON DELETE CASCADE,
    styles     TEXT NOT NULL,
    mood       TEXT NOT NULL,
    energy     INTEGER NOT NULL,
    vocals     TEXT NOT NULL,
    good_for   TEXT NOT NULL,
    confidence REAL NOT NULL,
    model      TEXT NOT NULL
) STRICT;

-- The last genres that a sweep proposed. question is the request that led to them.
CREATE TABLE proposal (
    only     INTEGER PRIMARY KEY CHECK (only = 1),
    question TEXT NOT NULL,
    genres   TEXT NOT NULL
) STRICT;

CREATE TABLE genres (
    position INTEGER PRIMARY KEY,
    name     TEXT NOT NULL UNIQUE,
    family   TEXT NOT NULL,
    styles   TEXT NOT NULL
) STRICT;

CREATE TABLE mixes (
    name     TEXT NOT NULL,
    position INTEGER NOT NULL,
    track_id INTEGER NOT NULL REFERENCES tracks (id) ON DELETE CASCADE,
    PRIMARY KEY (name, position)
) STRICT;

CREATE TABLE problems (
    kind     TEXT PRIMARY KEY,
    detail   TEXT NOT NULL,
    notified INTEGER NOT NULL
) STRICT;

CREATE TABLE facts (
    name  TEXT PRIMARY KEY,
    value INTEGER NOT NULL
) STRICT;

-- +goose Down
DROP TABLE facts;
DROP TABLE problems;
DROP TABLE mixes;
DROP TABLE genres;
DROP TABLE proposal;
DROP TABLE descriptions;
DROP TABLE attempts;
DROP TABLE leftovers;
DROP TABLE pairs;
DROP TABLE entries;
DROP TABLE playlists;
DROP TABLE sources;
DROP TABLE tracks;
