package screenshot

import (
	"errors"
	"image"
	"math"
)

// Handle identifies one of the eight resize handles.
type Handle string

const (
	HandleTopLeft     Handle = "top-left"
	HandleTop         Handle = "top"
	HandleTopRight    Handle = "top-right"
	HandleLeft        Handle = "left"
	HandleRight       Handle = "right"
	HandleBottomLeft  Handle = "bottom-left"
	HandleBottom      Handle = "bottom"
	HandleBottomRight Handle = "bottom-right"
)

// PointDIP is a point in display-independent pixels.
type PointDIP struct {
	X float64
	Y float64
}

// Mapping converts between a display's physical-pixel coordinate space and DIPs.
type Mapping struct {
	Origin image.Point
	Scale  float64
}

func NewMapping(origin image.Point, scale float64) (Mapping, error) {
	if scale <= 0 || math.IsNaN(scale) || math.IsInf(scale, 0) {
		return Mapping{}, errors.New("screenshot: display scale must be positive and finite")
	}
	return Mapping{Origin: origin, Scale: scale}, nil
}

func (m Mapping) ToDIP(point image.Point) (PointDIP, error) {
	if err := m.validate(); err != nil {
		return PointDIP{}, err
	}
	return PointDIP{
		X: float64(point.X-m.Origin.X) / m.Scale,
		Y: float64(point.Y-m.Origin.Y) / m.Scale,
	}, nil
}

func (m Mapping) ToPhysical(point PointDIP) (image.Point, error) {
	if err := m.validate(); err != nil {
		return image.Point{}, err
	}
	return image.Pt(
		m.Origin.X+int(math.Round(point.X*m.Scale)),
		m.Origin.Y+int(math.Round(point.Y*m.Scale)),
	), nil
}

func (m Mapping) validate() error {
	if m.Scale <= 0 || math.IsNaN(m.Scale) || math.IsInf(m.Scale, 0) {
		return errors.New("screenshot: display scale must be positive and finite")
	}
	return nil
}

func NormalizeRect(rect image.Rectangle) image.Rectangle {
	if rect.Min.X > rect.Max.X {
		rect.Min.X, rect.Max.X = rect.Max.X, rect.Min.X
	}
	if rect.Min.Y > rect.Max.Y {
		rect.Min.Y, rect.Max.Y = rect.Max.Y, rect.Min.Y
	}
	return rect
}

func Intersect(a, b image.Rectangle) image.Rectangle {
	if a.Empty() || b.Empty() {
		return image.Rectangle{}
	}
	rect := image.Rectangle{
		Min: image.Pt(max(a.Min.X, b.Min.X), max(a.Min.Y, b.Min.Y)),
		Max: image.Pt(min(a.Max.X, b.Max.X), min(a.Max.Y, b.Max.Y)),
	}
	if rect.Empty() {
		return image.Rectangle{}
	}
	return rect
}

func HandleRects(rect image.Rectangle, size int) map[Handle]image.Rectangle {
	rect = NormalizeRect(rect)
	if size <= 0 {
		return nil
	}
	half := size / 2
	center := image.Pt((rect.Min.X+rect.Max.X)/2, (rect.Min.Y+rect.Max.Y)/2)
	points := map[Handle]image.Point{
		HandleTopLeft: rect.Min, HandleTop: image.Pt(center.X, rect.Min.Y), HandleTopRight: image.Pt(rect.Max.X, rect.Min.Y),
		HandleLeft: image.Pt(rect.Min.X, center.Y), HandleRight: image.Pt(rect.Max.X, center.Y),
		HandleBottomLeft: image.Pt(rect.Min.X, rect.Max.Y), HandleBottom: image.Pt(center.X, rect.Max.Y), HandleBottomRight: rect.Max,
	}
	out := make(map[Handle]image.Rectangle, len(points))
	for handle, point := range points {
		out[handle] = image.Rect(point.X-half, point.Y-half, point.X+half, point.Y+half)
	}
	return out
}

func HitHandle(point image.Point, rect image.Rectangle, size int) (Handle, bool) {
	for handle, handleRect := range HandleRects(rect, size) {
		if image.Pt(point.X, point.Y).In(handleRect) {
			return handle, true
		}
	}
	return "", false
}
