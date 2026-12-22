// internal/config/schema.cue
package config

// Everything the user chooses. State that M3owsic learns lives in its database.
#Config: {
	// Library root. ~ is the home directory.
	library: *"~/Music/M3owsic" | string & !=""

	playlists: [...#Playlist] | *[] @go(Playlists,type=[]Playlist)

	download: #Download
	premium:  #Premium

	// Fingerprint scores from 0 to 1.
	duplicates: #Duplicates

	trash_days: *30 | int & >=1 @go(TrashDays,type=int)

	// Mixes, whole albums and noise in your playlists. hide keeps them out of the songs,
	// genres and mixes. Their playlists still have them.
	long_recordings: *"hide" | "show" @go(LongRecordings)

	volume: #Volume

	// How often the background timer syncs, such as 30m or 2h.
	sync_every: *"30m" | =~"^[1-9][0-9]*(m|h)$" @go(SyncEvery)

	claude: #Claude

	lastfm: #LastFM @go(LastFM)

	genres: #Genres

	player: #Player

	mixes: {[string]: #Mix} | *{}

	export: {[string]: #Export} | *{}

	alerts: #Alerts
}

#Playlist: {
	name: string & !=""
	url:  string & !="" @go(URL)
}

#Download: {
	// Songs loaded at the same time with Premium.
	parallel: *3 | int & >=1 & <=8 @go(Parallel,type=int)

	// Seconds between two songs without Premium, chosen at random in this range.
	// YouTube allows a guest only about 300 songs an hour.
	pause_min:   *4 | int & >=0          @go(PauseMin,type=int)
	pause_max:   *10 | int & >=pause_min @go(PauseMax,type=int)
	min_free_gb: *5 | int & >=0          @go(MinFreeGB,type=int)
}

#Volume: {
	// Makes all songs equally loud. Only a number in each file changes, which players apply,
	// so no sound is converted and off brings the old volume back.
	level: *"off" | "loud" | "balanced" | "quiet"

	// How loud each level is, in LUFS. Closer to 0 is louder. YouTube and Spotify play at
	// about -14. A quiet song gets louder only as far as it does not distort.
	loud:     *-11 | number & >=-40 & <0 @go(Loud,type=float64)
	balanced: *-14 | number & >=-40 & <0 @go(Balanced,type=float64)
	quiet:    *-18 | number & >=-40 & <0 @go(Quiet,type=float64)
}

#Premium: {
	// A browser that is signed in to YouTube, such as firefox. A profile can follow after
	// a colon, by its name or path. m3owsic login finds it.
	browser: *"" | =~"^(brave|chrome|chromium|edge|firefox|opera|vivaldi)([+][a-z0-9]+)?(:.+)?$"

	// Path of a cookies.txt export, instead of a browser on this computer. Without both,
	// songs load without signing in.
	cookies: *"" | string
}

#Duplicates: {
	match:     *0.95 | number & >0 & <=1 @go(Match,type=float64)
	uncertain: *0.8 | number & >0 & <=1  @go(Uncertain,type=float64)
}

#Claude: {
	// Empty uses the credentials of the Anthropic SDK.
	api_key?: string @secret() @go(APIKey,type=Secret)
	model:    *"claude-sonnet-5-5" | string & !=""
}

#LastFM: {
	api_key?: string @secret() @go(APIKey,type=Secret)
}

#Genres: {
	// At most this many, or 0 for as many as the library needs.
	count:         *0 | int & >=2 & <=60 @go(Count,type=int)
	detail:        *"balanced" | "broad" | "specific"
	levels:        *1 | 2               @go(Levels,type=int)
	max_secondary: *2 | int & >=0 & <=5 @go(MaxSecondary,type=int)
	// Songs that Claude is less sure of get no genre and wait for you.
	review_below: *0.4 | number & >=0 & <=1 @go(ReviewBelow,type=float64)
}

#Player: {
	// Program and arguments; {playlist} is the file. Empty opens the default app.
	command: [...string] | *[] @go(Command,type=[]string)
}

#Mood: "calm" | "dreamy" | "happy" | "energetic" | "dark" | "aggressive" | "sad" | "epic"

#Vocals: "none" | "samples" | "sung"

#Situation: "focus" | "relax" | "sleep" | "party" | "workout" | "gaming" | "driving"

#Mix: {
	genres: [...string] | *[] @go(Genres,type=[]string)
	exclude: [...string] | *[] @go(Exclude,type=[]string)
	moods: [...#Mood] | *[] @go(Moods,type=[]string)

	// One level or a range, such as 2-4.
	energy: *"" | =~"^[1-5](-[1-5])?$"

	vocals: [...#Vocals] | *[] @go(Vocals,type=[]string)
	good_for: [...#Situation] | *[] @go(GoodFor,type=[]string)

	// Such as 90d.
	added_within: *"" | =~"^[0-9]+d$" @go(AddedWithin)
}

#Export: {
	path:    string & !=""
	format:  *"original" | "opus" | "aac" | "mp3"
	quality: *"320k" | =~"^[1-9][0-9]*k$"
	include: [...string] | *[] @go(Include,type=[]string)

	// Such as 8GB. Empty uses the free space.
	max_size: *"" | =~"^[1-9][0-9]*(MB|GB)$" @go(MaxSize)
}

#Alerts: {
	action_needed: *true | bool @go(ActionNeeded)
	new_songs:     *true | bool @go(NewSongs)
}
