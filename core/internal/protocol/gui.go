package protocol

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/jpeg"
)

const MaxJPEG = 204800

func CaptureStream(payload Object) error {
	if _, present := payload["stream"]; present {
		return ErrParams
	}
	var b [32]byte
	rand.Read(b[:])
	payload["stream"] = base64.RawURLEncoding.EncodeToString(b[:])
	return nil
}
func VerifyCapture(result Object, b []byte) error {
	if len(b) > MaxJPEG {
		return ErrLimit
	}
	n, ok := result["bytes"].(json.Number)
	if !ok || Integer(n) != len(b) || result["sha256"] != fmt.Sprintf("%x", sha256.Sum256(b)) {
		return Code("ERR_HASH_MISMATCH")
	}
	c, err := jpeg.DecodeConfig(bytes.NewReader(b))
	if err != nil || max(c.Width, c.Height) > 1280 {
		return Code("ERR_CAPTURE_INVALID")
	}
	im, err := jpeg.Decode(bytes.NewReader(b))
	if err != nil {
		return Code("ERR_CAPTURE_INVALID")
	}
	for y := range c.Height {
		for x := range c.Width {
			r, g, b, _ := im.At(x, y).RGBA()
			if r|g|b != 0 {
				return nil
			}
		}
	}
	return Code("ERR_CAPTURE_INVALID")
}
