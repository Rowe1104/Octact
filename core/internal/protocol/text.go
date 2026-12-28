package protocol

import (
	"bytes"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
)

// ResultBudget reserves room for the request_status envelope.
const ResultBudget = MaxControl - 2048

// TextDecoder is a single strict output stream. Push must also be called
// with final=true at EOF, even after the caller's output budget is spent.
type TextDecoder struct {
	name    string
	decoder *encoding.Decoder
	pending []byte
}

func NewTextDecoder(name string) (*TextDecoder, error) {
	switch name {
	case "utf-8":
		name = "utf8"
	case "utf-16le":
		name = "utf16le"
	case "utf-16be":
		name = "utf16be"
	case "", "utf8", "utf16le", "utf16be", "gb18030":
	default:
		return nil, ErrEncoding
	}
	return &TextDecoder{name: name}, nil
}

var marks = []struct{ name, prefix string }{
	{"utf8", "\xef\xbb\xbf"}, {"utf16le", "\xff\xfe"}, {"utf16be", "\xfe\xff"},
}

// StartAtTail selects the file encoding from its actual header. A cropped
// window starts at a line boundary and must not consume another BOM.
func (d *TextDecoder) StartAtTail(header []byte) (string, error) {
	_, err := d.start(header, true)
	return d.name, err
}

func (d *TextDecoder) start(src []byte, final bool) (int, error) {
	skip := 0
	for _, m := range marks {
		if !final && len(src) < len(m.prefix) && bytes.HasPrefix([]byte(m.prefix), src) {
			return 0, nil
		}
		if bytes.HasPrefix(src, []byte(m.prefix)) {
			if d.name != "" && d.name != m.name {
				return 0, ErrEncoding
			}
			d.name = m.name
			skip = len(m.prefix)
			break
		}
	}
	switch d.name {
	case "", "utf8":
		d.name = "utf8"
		d.decoder = unicode.UTF8.NewDecoder()
	case "gb18030":
		d.decoder = simplifiedchinese.GB18030.NewDecoder()
	case "utf16le":
		d.decoder = unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM).NewDecoder()
	case "utf16be":
		d.decoder = unicode.UTF16(unicode.BigEndian, unicode.IgnoreBOM).NewDecoder()
	}
	return skip, nil
}

// x/text also accepts CP936's standalone 80 and a wider second-byte
// range for four-byte forms. Require the GB18030 byte grammar first.
func validGB(src []byte, final bool) bool {
	for len(src) > 0 {
		if src[0] < 128 {
			src = src[1:]
			continue
		}
		if src[0] == 128 || src[0] == 255 {
			return false
		}
		if len(src) < 2 {
			return !final
		}
		if src[1] >= 0x30 && src[1] <= 0x39 {
			if len(src) < 4 {
				return !final
			}
			if src[2] < 0x81 || src[2] > 0xfe || src[3] < 0x30 || src[3] > 0x39 {
				return false
			}
			src = src[4:]
		} else {
			if src[1] < 0x40 || src[1] == 0x7f || src[1] == 255 {
				return false
			}
			src = src[2:]
		}
	}
	return true
}

func (d *TextDecoder) Push(src []byte, final bool) ([]byte, error) {
	if len(d.pending) > 0 {
		src = append(d.pending, src...)
		d.pending = nil
	}
	if d.decoder == nil {
		n, err := d.start(src, final)
		if err != nil {
			return nil, err
		}
		if d.decoder == nil {
			d.pending = bytes.Clone(src)
			return nil, nil
		}
		src = src[n:]
	}
	if d.name == "gb18030" && !validGB(src, final) {
		return nil, ErrEncoding
	}
	dst := make([]byte, 3*len(src)+4)
	n, used, err := d.decoder.Transform(dst, src, final)
	if err == transform.ErrShortSrc && !final {
		d.pending = bytes.Clone(src[used:])
	} else if err != nil || used != len(src) {
		return nil, ErrEncoding
	}
	if !utf8.Valid(dst[:n]) || bytes.ContainsRune(dst[:n], utf8.RuneError) {
		return nil, ErrEncoding
	}
	return dst[:n], nil
}

// DecodeConsole converts raw process, terminal, or log bytes into strictly valid
// UTF-8 without U+FFFD replacement characters. Valid UTF-8 is returned directly;
// UTF-16 BOMs and Windows OEM/GB18030 streams are decoded cleanly; any remaining
// arbitrary bytes are escaped as \xNN so callers never observe garbled output.
func DecodeConsole(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	if bytes.HasPrefix(raw, []byte{0xef, 0xbb, 0xbf}) {
		raw = raw[3:]
	}
	if utf8.Valid(raw) && !bytes.ContainsRune(raw, utf8.RuneError) {
		return string(raw)
	}
	if bytes.HasPrefix(raw, []byte{0xff, 0xfe}) {
		if d, err := NewTextDecoder("utf16le"); err == nil {
			if out, err := d.Push(raw, true); err == nil {
				return string(out)
			}
		}
	}
	if bytes.HasPrefix(raw, []byte{0xfe, 0xff}) {
		if d, err := NewTextDecoder("utf16be"); err == nil {
			if out, err := d.Push(raw, true); err == nil {
				return string(out)
			}
		}
	}
	if d, err := NewTextDecoder("gb18030"); err == nil {
		if out, err := d.Push(raw, true); err == nil {
			return string(out)
		}
	}
	// Mixed stream (e.g. partial UTF-8 + GB18030 lines): decode chunk by chunk
	// and escape only unrecoverable bytes, never emitting U+FFFD.
	var b bytes.Buffer
	b.Grow(len(raw))
	for i := 0; i < len(raw); {
		if raw[i] < 0x80 {
			b.WriteByte(raw[i])
			i++
			continue
		}
		if r, size := utf8.DecodeRune(raw[i:]); r != utf8.RuneError && size > 1 {
			b.Write(raw[i : i+size])
			i += size
			continue
		}
		if i+2 <= len(raw) && validGB(raw[i:i+2], true) {
			if out, _, err := transform.Bytes(simplifiedchinese.GB18030.NewDecoder(), raw[i:i+2]); err == nil && utf8.Valid(out) && !bytes.ContainsRune(out, utf8.RuneError) {
				b.Write(out)
				i += 2
				continue
			}
		}
		if i+4 <= len(raw) && validGB(raw[i:i+4], true) {
			if out, _, err := transform.Bytes(simplifiedchinese.GB18030.NewDecoder(), raw[i:i+4]); err == nil && utf8.Valid(out) && !bytes.ContainsRune(out, utf8.RuneError) {
				b.Write(out)
				i += 4
				continue
			}
		}
		const hex = "0123456789abcdef"
		b.WriteString(`\x`)
		b.WriteByte(hex[raw[i]>>4])
		b.WriteByte(hex[raw[i]&0x0f])
		i++
	}
	return b.String()
}
