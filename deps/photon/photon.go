// Package photon binds `@silvia-odwyer/photon-node` to Go's standard image decoders
// and golang.org/x/image (draw + webp).
package photon

import (
	"bytes"
	"image"
	_ "image/gif"

	_ "golang.org/x/image/bmp"
	"image/jpeg"
	"image/png"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
	"scriptgo/rt"
)

// SamplingFilter matches Photon's SamplingFilter enum.
var SamplingFilter = func() *rt.Object {
	o := rt.NewObject()
	o.Put("Nearest", float64(1))
	o.Put("Triangle", float64(2))
	o.Put("CatmullRom", float64(3))
	o.Put("Gaussian", float64(4))
	o.Put("Lanczos3", float64(5))
	return o
}()

// PhotonImage holds decoded RGBA pixels matching photon-node's PhotonImage API.
type PhotonImage struct {
	img *image.NRGBA
}

// NewPhotonImage implements `new photon.PhotonImage(rawPixels, width, height)`.
func NewPhotonImage(rawPixels *rt.Bytes, width, height float64) *PhotonImage {
	w, h := int(width), int(height)
	rgba := image.NewNRGBA(image.Rect(0, 0, w, h))
	if rawPixels != nil {
		copy(rgba.Pix, rawPixels.Data)
	}
	return &PhotonImage{img: rgba}
}

// NewFromByteslice implements `PhotonImage.new_from_byteslice(bytes)`.
func NewFromByteslice(data rt.Value) *PhotonImage {
	var raw []byte
	switch b := data.(type) {
	case *rt.Bytes:
		if b != nil {
			raw = b.Data
		}
	default:
		rt.Throw(rt.NewTypeError("expected Uint8Array"))
	}
	decoded, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		rt.Throw(rt.NewError("failed to decode image: " + err.Error()))
	}
	bounds := decoded.Bounds()
	nrgba := image.NewNRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	draw.Draw(nrgba, nrgba.Bounds(), decoded, bounds.Min, draw.Src)
	return &PhotonImage{img: nrgba}
}

func (p *PhotonImage) Get_width() float64 {
	if p == nil || p.img == nil {
		return 0
	}
	return float64(p.img.Bounds().Dx())
}

func (p *PhotonImage) Get_height() float64 {
	if p == nil || p.img == nil {
		return 0
	}
	return float64(p.img.Bounds().Dy())
}

func (p *PhotonImage) Get_raw_pixels() *rt.Bytes {
	if p == nil || p.img == nil {
		return rt.BytesFromSlice(nil, false)
	}
	cp := make([]byte, len(p.img.Pix))
	copy(cp, p.img.Pix)
	return rt.BytesFromSlice(cp, false)
}

func (p *PhotonImage) Get_bytes() *rt.Bytes {
	if p == nil || p.img == nil {
		return rt.BytesFromSlice(nil, false)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, p.img); err != nil {
		rt.Throw(rt.NewError("png encode failed: " + err.Error()))
	}
	return rt.BytesFromSlice(buf.Bytes(), false)
}

func (p *PhotonImage) Get_bytes_jpeg(quality float64) *rt.Bytes {
	if p == nil || p.img == nil {
		return rt.BytesFromSlice(nil, false)
	}
	q := int(quality)
	if q < 1 {
		q = 1
	}
	if q > 100 {
		q = 100
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, p.img, &jpeg.Options{Quality: q}); err != nil {
		rt.Throw(rt.NewError("jpeg encode failed: " + err.Error()))
	}
	return rt.BytesFromSlice(buf.Bytes(), false)
}

func (p *PhotonImage) Free() {
	if p != nil {
		p.img = nil
	}
}

// GetField supports dynamic property access on *PhotonImage.
func (p *PhotonImage) GetField(name string) (rt.Value, bool) {
	switch name {
	case "get_width":
		return func() rt.Value { return p.Get_width() }, true
	case "get_height":
		return func() rt.Value { return p.Get_height() }, true
	case "get_raw_pixels":
		return func() rt.Value { return p.Get_raw_pixels() }, true
	case "get_bytes":
		return func() rt.Value { return p.Get_bytes() }, true
	case "get_bytes_jpeg":
		return func(q rt.Value) rt.Value { return p.Get_bytes_jpeg(rt.ToNumber(q)) }, true
	case "free":
		return func() rt.Value { p.Free(); return rt.Undefined }, true
	}
	return nil, false
}

func (p *PhotonImage) SetField(string, rt.Value) bool { return false }

func (p *PhotonImage) HasMethod(name string) bool {
	_, ok := p.GetField(name)
	return ok
}

func (p *PhotonImage) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	switch name {
	case "get_width":
		return p.Get_width(), true
	case "get_height":
		return p.Get_height(), true
	case "get_raw_pixels":
		return p.Get_raw_pixels(), true
	case "get_bytes":
		return p.Get_bytes(), true
	case "get_bytes_jpeg":
		q := 80.0
		if len(args) > 0 {
			q = rt.ToNumber(args[0])
		}
		return p.Get_bytes_jpeg(q), true
	case "free":
		p.Free()
		return rt.Undefined, true
	}
	return nil, false
}

// Resize implements `photon.resize(img, width, height, samplingFilter)`.
func Resize(img *PhotonImage, width, height float64, filter ...rt.Value) *PhotonImage {
	if img == nil || img.img == nil {
		rt.Throw(rt.NewError("image is freed"))
	}
	w, h := int(width), int(height)
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	var scaler draw.Scaler = draw.CatmullRom
	if len(filter) > 0 {
		switch int(rt.ToNumber(filter[0])) {
		case 1:
			scaler = draw.NearestNeighbor
		case 2:
			scaler = draw.BiLinear
		}
	}
	scaler.Scale(dst, dst.Bounds(), img.img, img.img.Bounds(), draw.Over, nil)
	return &PhotonImage{img: dst}
}

// Fliph mirrors img horizontally in place.
func Fliph(img *PhotonImage) {
	if img == nil || img.img == nil {
		return
	}
	b := img.img.Bounds()
	w, h := b.Dx(), b.Dy()
	for y := 0; y < h; y++ {
		for x := 0; x < w/2; x++ {
			i := img.img.PixOffset(x, y)
			j := img.img.PixOffset(w-1-x, y)
			for c := 0; c < 4; c++ {
				img.img.Pix[i+c], img.img.Pix[j+c] = img.img.Pix[j+c], img.img.Pix[i+c]
			}
		}
	}
}

// Flipv mirrors img vertically in place.
func Flipv(img *PhotonImage) {
	if img == nil || img.img == nil {
		return
	}
	b := img.img.Bounds()
	w, h := b.Dx(), b.Dy()
	rowBytes := w * 4
	tmp := make([]byte, rowBytes)
	for y := 0; y < h/2; y++ {
		top := img.img.PixOffset(0, y)
		bot := img.img.PixOffset(0, h-1-y)
		copy(tmp, img.img.Pix[top:top+rowBytes])
		copy(img.img.Pix[top:top+rowBytes], img.img.Pix[bot:bot+rowBytes])
		copy(img.img.Pix[bot:bot+rowBytes], tmp)
	}
}

func init() {
	// Pi loads photon with `await import("@silvia-odwyer/photon-node")`.
	rt.RegisterBuiltinModule("@silvia-odwyer/photon-node", func() rt.Value { return Module() })
}

// photonImageClass is the PhotonImage class as a value: `new
// PhotonImage(pixels, width, height)` and `PhotonImage.new_from_byteslice`.
type photonImageClass struct{}

func (photonImageClass) Call(args ...rt.Value) rt.Value {
	arg := func(i int) rt.Value {
		if i < len(args) {
			return args[i]
		}
		return rt.Undefined
	}
	px, ok := arg(0).(*rt.Bytes)
	if !ok {
		px = rt.NewUint8Array(arg(0))
	}
	return NewPhotonImage(px, rt.ToNumber(arg(1)), rt.ToNumber(arg(2)))
}

func (photonImageClass) GetField(name string) (rt.Value, bool) {
	if name == "new_from_byteslice" {
		return func(b rt.Value) rt.Value { return NewFromByteslice(b) }, true
	}
	return nil, false
}

func (photonImageClass) SetField(string, rt.Value) bool { return false }

// Module returns the dynamic namespace object for `await import("@silvia-odwyer/photon-node")`.
func Module() *rt.Object {
	mod := rt.NewObject()
	mod.Put("PhotonImage", photonImageClass{})
	mod.Put("SamplingFilter", SamplingFilter)
	mod.Put("resize", func(img, w, h rt.Value, f ...rt.Value) rt.Value {
		return Resize(img.(*PhotonImage), rt.ToNumber(w), rt.ToNumber(h), f...)
	})
	mod.Put("fliph", func(img rt.Value) rt.Value { Fliph(img.(*PhotonImage)); return rt.Undefined })
	mod.Put("flipv", func(img rt.Value) rt.Value { Flipv(img.(*PhotonImage)); return rt.Undefined })
	return mod
}
