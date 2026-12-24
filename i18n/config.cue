// i18n/config.cue

defaultLocale: "en"
locales: ["en", "pl"]
targets: ["backend"]
roots: ["locales"]

namespaces: {
	cli: {targets: ["backend"]}
	tui: {targets: ["backend"]}
}

scan: ["../internal"]

// go:embed cannot reach outside its own package, so the bundle lands in the
// package that embeds it.
outputs: {backend: "../internal/messages"}

go: {package: "messages"}
