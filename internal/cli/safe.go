package cli

import (
	"fmt"
	"os"
	"path"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// cleanText removes control characters, except newline and tab, from text shown on a terminal.
// Mail subjects, bodies, display names and file names are chosen by other people: an escape
// sequence in them could rewrite what the terminal shows (for instance hide a Bcc in the send
// confirmation) or reach terminal features such as the clipboard. Invalid UTF-8 becomes U+FFFD,
// which also neutralises single-byte C1 controls. JSON output goes through escapeInvisible.
func cleanText(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if unicode.IsControl(r) || isInvisible(r) {
			return -1
		}
		return r
	}, s)
}

// oneLine puts a value on one line. A subject or a name with a line break could otherwise add
// lines of its own to the output, such as a message that does not exist.
func oneLine(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '\n', '\r', '\t', '\v', '\f', '\u0085', '\u2028', '\u2029':
			return ' '
		}
		return r
	}, s)
}

// lineArgs applies oneLine to the values of a formatted line.
func lineArgs(args []any) []any {
	out := make([]any, len(args))
	for i, arg := range args {
		switch v := arg.(type) {
		case string:
			arg = oneLine(v)
		case error:
			arg = oneLine(v.Error())
		case []string:
			lines := make([]string, len(v))
			for j := range v {
				lines[j] = oneLine(v[j])
			}
			arg = lines
		}
		out[i] = arg
	}
	return out
}

// escapeInvisible writes the characters cleanText drops as \uXXXX. The JSON encoder escapes only
// the ASCII ones. In valid JSON the others can only be inside strings, so programs still read
// the same values.
func escapeInvisible(data []byte) []byte {
	out := make([]byte, 0, len(data))
	for _, r := range string(data) {
		switch {
		case r < 0x7f || (!unicode.IsControl(r) && !isInvisible(r)):
			out = utf8.AppendRune(out, r)
		case r > 0xffff:
			hi, lo := utf16.EncodeRune(r)
			out = fmt.Appendf(out, `\u%04x\u%04x`, hi, lo)
		default:
			out = fmt.Appendf(out, `\u%04x`, r)
		}
	}
	return out
}

// isInvisible reports the invisible characters that reorder text, used to disguise file names
// ("invoice\u202Efdp.exe" displays as "invoiceexe.pdf"), and the Unicode tag characters, which
// can carry instructions that a person does not see and a language model reads.
func isInvisible(r rune) bool {
	return r == '\u061C' || r == '\u200E' || r == '\u200F' || (r >= '\u202A' && r <= '\u202E') ||
		(r >= '\u2066' && r <= '\u2069') || (r >= 0xE0000 && r <= 0xE007F)
}

// localName turns a file name chosen by someone else (a mail attachment, a kDrive file) into a
// name that is safe to create in a local directory: no directory parts, no control or
// reordering characters, nothing Windows refuses, and never a hidden file such as ".bashrc".
func localName(name string) string {
	name = path.Base(strings.ReplaceAll(name, `\`, "/")) // the same on every OS
	name = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsControl(r) || isInvisible(r):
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
