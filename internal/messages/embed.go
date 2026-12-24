// internal/messages/embed.go

// Package messages holds the generated S99Locale catalogs and picks the language.
package messages

import (
	"os"
	"slices"
	"strings"

	"github.com/nicksnyder/go-i18n/v2/i18n"
)

var bundle = NewBundle()

// Localizer resolves messages in one language, falling back to the default.
func Localizer(lang string) *i18n.Localizer {
	return i18n.NewLocalizer(bundle, lang, DefaultLocale)
}

// Has reports whether there is a catalog for lang.
func Has(lang string) bool { return slices.Contains(Locales, lang) }

// LanguageFromEnv returns the language used when --lang is not given.
func LanguageFromEnv() string {
	for _, name := range []string{"M3OWSIC_LANG", "LC_ALL", "LC_MESSAGES", "LANG"} {
		value := strings.TrimSpace(os.Getenv(name))
		if value == "" {
			continue
		}
		// The first variable that is set decides. pl_PL.UTF-8 and pl@euro both mean pl;
		// C and POSIX match no catalog and select the default.
		value, _, _ = strings.Cut(value, ".")
		value, _, _ = strings.Cut(value, "@")
		value, _, _ = strings.Cut(value, "_")
		if value = strings.ToLower(value); Has(value) {
			return value
		}
		return DefaultLocale
	}
	return DefaultLocale
}
