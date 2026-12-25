package logs

import "nasportal/internal/model"

func invalid(format string, a ...any) error { return model.Errorf(model.KindInvalid, format, a...) }
func denied(format string, a ...any) error  { return model.Errorf(model.KindDenied, format, a...) }
func unavailable(format string, a ...any) error {
	return model.Errorf(model.KindUnavailable, format, a...)
}
