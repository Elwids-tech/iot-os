// Package finfo names a file's type from its content as PHP's finfo does
// (`(new finfo(FILEINFO_MIME_TYPE))->file($path)`), so an upload is taken or refused
// as the PHP build would.
//
// PHP 8.4 carries its own copy of libmagic 5.45. The checks that decide most uploads
// are ported here from that copy (ext/fileinfo/libmagic: funcs.c file_buffer,
// encoding.c, is_json.c, is_csv.c): an empty or one-byte file, JSON, and CSV, which the
// `file` command of other versions answers differently. The rest, libmagic's database
// of magic numbers and text patterns, comes from the `file` command, told to skip its
// own JSON and CSV checks.
package finfo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

const (
	// bytesMax is how much of a file libmagic reads (FILE_BYTES_MAX).
	bytesMax = 7 << 20
	// encodingMax is how much of it libmagic reads to decide whether it is text
	// (FILE_ENCODING_MAX).
	encodingMax = 64 << 10
	// timeout bounds the `file` command.
	timeout = 10 * time.Second
)

// MimeType is the type finfo gives content.
func MimeType(ctx context.Context, content []byte) (string, error) {
	switch len(content) {
	case 0:
		return "application/x-empty", nil
	case 1:
		// "very short file (no magic)"
		return "application/octet-stream", nil
	}
	read := content
	if len(read) > bytesMax {
		read = read[:bytesMax]
	}
	switch isJSON(read) {
	case 1:
		return "application/json", nil
	case 2:
		return "application/x-ndjson", nil
	}
	if looksText(read) && isCSV(read) {
		return "text/csv", nil
	}

	kind, err := magic(ctx, content)
	// PHP's magic database names anything opening with `%!` PostScript; newer ones
	// (file 5.46, and Ubuntu's 5.45) want more of the header and call a bare one text.
	if err == nil && kind == "text/plain" && bytes.HasPrefix(content, []byte("%!")) {
		kind = "application/postscript"
	}

	return kind, err
}

// magic is the `file` command's answer from its magic database alone.
func magic(ctx context.Context, content []byte) (string, error) {
	file, err := os.CreateTemp("", "finfo-")
	if err != nil {
		return "", err
	}
	defer os.Remove(file.Name())
	if _, err := file.Write(content); err != nil {
		file.Close()

		return "", err
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	command := exec.CommandContext(ctx, "file", "--brief", "--mime-type", "--exclude", "json", "--exclude", "csv", "--", file.Name())
	command.Env = append(os.Environ(), "LC_ALL=C")
	var stderr bytes.Buffer
	command.Stderr = &stderr
	out, err := command.Output()
	if err != nil {
		return "", fmt.Errorf("finfo: file: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	kind := strings.TrimSpace(string(out))
	if kind == "" || strings.ContainsAny(kind, " \n") {
		return "", errors.New("finfo: file answered " + kind)
	}

	return kind, nil
}

// Character classes of encoding.c's text_chars: never in text, ASCII text, ISO-8859
// text, and non-ISO extended ASCII.
const (
	f = iota
	t
	i
	x
)

var textChars = [256]byte{
	f, f, f, f, f, f, f, t, t, t, t, t, t, t, f, f, // 0x0X
	f, f, f, f, f, f, f, f, f, f, f, t, f, f, f, f, // 0x1X
	t, t, t, t, t, t, t, t, t, t, t, t, t, t, t, t, // 0x2X
	t, t, t, t, t, t, t, t, t, t, t, t, t, t, t, t, // 0x3X
	t, t, t, t, t, t, t, t, t, t, t, t, t, t, t, t, // 0x4X
	t, t, t, t, t, t, t, t, t, t, t, t, t, t, t, t, // 0x5X
	t, t, t, t, t, t, t, t, t, t, t, t, t, t, t, t, // 0x6X
	t, t, t, t, t, t, t, t, t, t, t, t, t, t, t, f, // 0x7X
	x, x, x, x, x, t, x, x, x, x, x, x, x, x, x, x, // 0x8X
	x, x, x, x, x, x, x, x, x, x, x, x, x, x, x, x, // 0x9X
	i, i, i, i, i, i, i, i, i, i, i, i, i, i, i, i, // 0xaX
	i, i, i, i, i, i, i, i, i, i, i, i, i, i, i, i, // 0xbX
	i, i, i, i, i, i, i, i, i, i, i, i, i, i, i, i, // 0xcX
	i, i, i, i, i, i, i, i, i, i, i, i, i, i, i, i, // 0xdX
	i, i, i, i, i, i, i, i, i, i, i, i, i, i, i, i, // 0xeX
	i, i, i, i, i, i, i, i, i, i, i, i, i, i, i, i, // 0xfX
}

// looksText is file_encoding's verdict on the first encodingMax bytes. Every check
// before the extended-ASCII one (ASCII, UTF-8 with or without a BOM, ISO-8859) takes
// only what extended ASCII also takes, so these four decide it.
func looksText(content []byte) bool {
	if len(content) > encodingMax {
		content = content[:encodingMax]
	}

	return looks(content, x) || looksUCS32(content) || looksUCS16(content) || looksEBCDIC(content)
}

// looks is the LOOKS macro: every byte's class is at most the widest allowed.
func looks(content []byte, widest byte) bool {
	for _, b := range content {
		if class := textChars[b]; class == f || class > widest {
			return false
		}
	}

	return true
}

func looksUCS16(content []byte) bool {
	if len(content) < 2 {
		return false
	}
	var bigEnd bool
	switch {
	case content[0] == 0xff && content[1] == 0xfe:
	case content[0] == 0xfe && content[1] == 0xff:
		bigEnd = true
	default:
		return false
	}
	var hi uint32
	for at := 2; at+1 < len(content); at += 2 {
		var uc uint32
		if bigEnd {
			uc = uint32(content[at+1]) | uint32(content[at])<<8
		} else {
			uc = uint32(content[at]) | uint32(content[at+1])<<8
		}
		if uc == 0xfffe || uc == 0xffff || uc >= 0xfdd0 && uc <= 0xfdef {
			return false
		}
		if hi != 0 {
			if uc < 0xdc00 || uc > 0xdfff {
				return false
			}
			uc = 0x10000 + 0x400*(hi-1) + (uc - 0xdc00)
			hi = 0
		}
		if uc < 128 && textChars[uc] != t {
			return false
		}
		if uc >= 0xd800 && uc <= 0xdbff {
			hi = uc - 0xd800 + 1
		}
		if uc >= 0xdc00 && uc <= 0xdfff {
			return false
		}
	}

	return true
}

func looksUCS32(content []byte) bool {
	if len(content) < 4 {
		return false
	}
	var bigEnd bool
	switch {
	case content[0] == 0xff && content[1] == 0xfe && content[2] == 0 && content[3] == 0:
	case content[0] == 0 && content[1] == 0 && content[2] == 0xfe && content[3] == 0xff:
		bigEnd = true
	default:
		return false
	}
	for at := 4; at+3 < len(content); at += 4 {
		var uc uint32
		if bigEnd {
			uc = uint32(content[at+3]) | uint32(content[at+2])<<8 | uint32(content[at+1])<<16 | uint32(content[at])<<24
		} else {
			uc = uint32(content[at]) | uint32(content[at+1])<<8 | uint32(content[at+2])<<16 | uint32(content[at+3])<<24
		}
		if uc == 0xfffe || uc < 128 && textChars[uc] != t {
			return false
		}
	}

	return true
}

// ebcdicToASCII is encoding.c's table, after the dd(1) rationale in POSIX P1003.2.
var ebcdicToASCII = [256]byte{
	0, 1, 2, 3, 156, 9, 134, 127, 151, 141, 142, 11, 12, 13, 14, 15,
	16, 17, 18, 19, 157, 133, 8, 135, 24, 25, 146, 143, 28, 29, 30, 31,
	128, 129, 130, 131, 132, 10, 23, 27, 136, 137, 138, 139, 140, 5, 6, 7,
	144, 145, 22, 147, 148, 149, 150, 4, 152, 153, 154, 155, 20, 21, 158, 26,
	' ', 160, 161, 162, 163, 164, 165, 166, 167, 168, 213, '.', '<', '(', '+', '|',
	'&', 169, 170, 171, 172, 173, 174, 175, 176, 177, '!', '$', '*', ')', ';', '~',
	'-', '/', 178, 179, 180, 181, 182, 183, 184, 185, 203, ',', '%', '_', '>', '?',
	186, 187, 188, 189, 190, 191, 192, 193, 194, '`', ':', '#', '@', '\'', '=', '"',
	195, 'a', 'b', 'c', 'd', 'e', 'f', 'g', 'h', 'i', 196, 197, 198, 199, 200, 201,
	202, 'j', 'k', 'l', 'm', 'n', 'o', 'p', 'q', 'r', '^', 204, 205, 206, 207, 208,
	209, 229, 's', 't', 'u', 'v', 'w', 'x', 'y', 'z', 210, 211, 212, '[', 214, 215,
	216, 217, 218, 219, 220, 221, 222, 223, 224, 225, 226, 227, 228, ']', 230, 231,
	'{', 'A', 'B', 'C', 'D', 'E', 'F', 'G', 'H', 'I', 232, 233, 234, 235, 236, 237,
	'}', 'J', 'K', 'L', 'M', 'N', 'O', 'P', 'Q', 'R', 238, 239, 240, 241, 242, 243,
	'\\', 159, 'S', 'T', 'U', 'V', 'W', 'X', 'Y', 'Z', 244, 245, 246, 247, 248, 249,
	'0', '1', '2', '3', '4', '5', '6', '7', '8', '9', 250, 251, 252, 253, 254, 255,
}

// looksEBCDIC is EBCDIC that reads as ASCII or ISO-8859 text once translated.
func looksEBCDIC(content []byte) bool {
	translated := make([]byte, len(content))
	for at, b := range content {
		translated[at] = ebcdicToASCII[b]
	}

	return looks(translated, i)
}

// isCSV is is_csv.c: lines of the same number of commas, quoted fields skipped, at
// least two lines, judged on the first ten.
func isCSV(content []byte) bool {
	const lines = 10
	fields, first, newlines := 0, 0, 0
	for at := 0; at < len(content); {
		c := content[at]
		at++
		switch c {
		case '"':
			at = eatQuote(content, at)
		case ',':
			fields++
		case '\n':
			newlines++
			if newlines == lines {
				return first != 0 && first == fields
			}
			if first == 0 {
				if fields == 0 {
					return false
				}
				first = fields
			} else if first != fields {
				return false
			}
			fields = 0
		}
	}

	return first != 0 && newlines >= 2
}

// eatQuote passes a quoted field, a doubled quote kept inside it.
func eatQuote(content []byte, at int) int {
	quote := false
	for at < len(content) {
		c := content[at]
		at++
		if c != '"' {
			if quote {
				return at - 1
			}

			continue
		}
		quote = !quote
	}

	return len(content)
}
