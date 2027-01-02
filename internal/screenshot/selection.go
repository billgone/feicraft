package screenshot

import "image"

// SelectionState 保存拖拽/手柄调整选区的纯交互状态。
type SelectionState struct {
	Rect     image.Rectangle
	Active   bool
	Handle   Handle
	anchor   image.Point
	original image.Rectangle
}

func (s *SelectionState) Begin(point image.Point) {
	s.Active = true
	s.Handle = ""
	s.anchor = point
	s.Rect = image.Rectangle{}
}

func (s *SelectionState) BeginHandle(handle Handle, point image.Point) bool {
	if _, ok := HitHandle(point, s.Rect, 8); !ok {
		return false
	}
	s.Active = true
	s.Handle = handle
	s.anchor = point
	s.original = s.Rect
	return true
}

func (s *SelectionState) Move(point image.Point) {
	if !s.Active {
		return
	}
	if s.Handle == "" {
		s.Rect = NormalizeRect(image.Rectangle{Min: s.anchor, Max: point})
		return
	}
	rect := s.original
	switch s.Handle {
	case HandleTopLeft:
		rect.Min.X = min(point.X, rect.Max.X-1)
		rect.Min.Y = min(point.Y, rect.Max.Y-1)
	case HandleTop:
		rect.Min.Y = min(point.Y, rect.Max.Y-1)
	case HandleTopRight:
		rect.Max.X = max(point.X, rect.Min.X+1)
		rect.Min.Y = min(point.Y, rect.Max.Y-1)
	case HandleLeft:
		rect.Min.X = min(point.X, rect.Max.X-1)
	case HandleRight:
		rect.Max.X = max(point.X, rect.Min.X+1)
	case HandleBottomLeft:
		rect.Min.X = min(point.X, rect.Max.X-1)
		rect.Max.Y = max(point.Y, rect.Min.Y+1)
	case HandleBottom:
		rect.Max.Y = max(point.Y, rect.Min.Y+1)
	case HandleBottomRight:
		rect.Max.X = max(point.X, rect.Min.X+1)
		rect.Max.Y = max(point.Y, rect.Min.Y+1)
	}
	s.Rect = rect
}

func (s *SelectionState) End() {
	s.Active = false
	s.Handle = ""
	s.original = image.Rectangle{}
}
