package node

import (
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"testing"

	"octact/core/ports"
)

// Include result serialization, but exclude desktop traversal, transport,
// and MCP framing. All fixtures are deterministic and synthetic.
func BenchmarkGUISnapshotResult(b *testing.B) {
	w := perfWindow()
	elems := make([]ports.Element, 2000)
	for i := range elems {
		elems[i] = ports.Element{
			ID: fmt.Sprint(i), Role: "button", Name: fmt.Sprintf("任务 %04d", i),
			Enabled: true, Actions: []string{"click"},
		}
	}
	for _, mode := range []string{"full", "query", "one_change", "unchanged"} {
		b.Run(mode, func(b *testing.B) {
			e := &Engine{}
			opts := SnapshotOptions{scope: "local:test"}
			if mode == "query" {
				opts.Query = "任务 1234"
			}
			delta := mode == "one_change" || mode == "unchanged"
			if delta {
				opts.Since = readSnapshot(b, e, w, elems, opts)["snapshot_id"].(string)
			}
			size := 0
			b.ReportAllocs()
			for b.Loop() {
				if mode == "one_change" {
					elems[1234].Enabled = !elems[1234].Enabled
				}
				out := readSnapshot(b, e, w, elems, opts)
				if out["delta"] != delta {
					b.Fatal("unexpected snapshot mode")
				}
				if delta {
					opts.Since = out["snapshot_id"].(string)
				}
				data, err := json.Marshal(out)
				if err != nil {
					b.Fatal(err)
				}
				size = len(data)
			}
			b.ReportMetric(float64(size), "json-B/op")
		})
	}
}

func BenchmarkGUICaptureResult(b *testing.B) {
	src := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
	// Gradient tiles and fine lines exercise both continuous color and edges.
	for y := range 1080 {
		for x := range 1920 {
			c := color.RGBA{R: uint8(x / 4), G: uint8(y / 4), B: uint8(x/80 + y/45), A: 255}
			if x%80 == 0 || y%45 == 0 {
				c = color.RGBA{A: 255}
			}
			src.SetRGBA(x, y, c)
		}
	}
	benchmarkFrame(b, "grid", src)
	// A deterministic texture simulates a live image pane inside the GUI.
	// JPEG can be larger than PNG for the flat grid alone.
	var seed uint32 = 1
	for y := range 1080 {
		for x := range 1440 {
			seed = 1664525*seed + 1013904223
			level := uint8(seed >> 27)
			src.SetRGBA(x, y, color.RGBA{R: uint8(x/8) + level, G: uint8(y/5) + level, B: 100 + level, A: 255})
		}
	}
	benchmarkFrame(b, "texture", src)
}

func benchmarkFrame(b *testing.B, name string, src image.Image) {
	for _, opt := range []CaptureOptions{{Format: "png"}, {Format: "png", MaxEdge: 960}, {Format: "jpeg", MaxEdge: 960, Quality: 85}} {
		b.Run(fmt.Sprintf("%s/%s_%d", name, opt.Format, opt.MaxEdge), func(b *testing.B) {
			size := 0
			b.ReportAllocs()
			for b.Loop() {
				out := readCapture(b, src, opt)
				data, err := json.Marshal(out)
				if err != nil {
					b.Fatal(err)
				}
				size = len(data)
			}
			b.ReportMetric(float64(size), "json-B/op")
		})
	}
}
