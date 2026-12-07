package cli

import (
	"fmt"
	"os"
	"path"
	"strings"
	"unicode"
)

// cleanText removes control characters, except newline and tab, from text shown on a terminal.
// Mail subjects, bodies, display names and file names are chosen by other people: an escape
// sequence in them could rewrite what the terminal shows (for instance hide a Bcc in the send
// confirmation) or reach terminal features such as the clipboard. Invalid UTF-8 becomes U+FFFD,
// which also neutralises single-byte C1 controls. JSON output is escaped by the encoder instead.
func cleanText(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if unicode.IsControl(r) || isBidiControl(r) {
			return -1
		}
		return r
	}, s)
}

// isBidiControl reports the invisible characters that reorder text, used to disguise file names
// ("invoice\u202Efdp.exe" displays as "invoiceexe.pdf").
func isBidiControl(r rune) bool {
	return r == '\u200E' || r == '\u200F' || (r >= '\u202A' && r <= '\u202E') || (r >= '\u2066' && r <= '\u2069')
}

// localName turns a file name chosen by someone else (a mail attachment, a kDrive file) into a
// name that is safe to create in a local directory: no directory parts, no control or
// reordering characters, nothing Windows refuses, and never a hidden file such as ".bashrc".
func localName(name string) string {
	name = path.Base(strings.ReplaceAll(name, `\`, "/")) // the same on every OS
	name = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsControl(r) || isBidiControl(r):
			return -1
		case strings.ContainsRune(`:*?"<>|`, r):
			return '_'
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	switch {
	case name == "" || name == "." || name == ".." || name == "/":
		return "download"
	case strings.HasPrefix(name, "."):
		return "_" + name
	}
	return name
}

// placeDownload moves a finished download to target. It never replaces an existing file
// unless force is set: the default name comes from the sender, and overwriting silently would
// let a mail replace any file in the directory.
func placeDownload(tmp, target string, force bool) error {
	if !force {
		if _, err := os.Lstat(target); err == nil {
			return fmt.Errorf("%s already exists: choose another name with -o, or replace it with --force", target)
		}
	}
	return os.Rename(tmp, target)
}
