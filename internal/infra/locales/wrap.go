package locales

import "errors"

type wrappedError struct {
	msg string
	err error
}

func (e wrappedError) Error() string { return e.msg }
func (e wrappedError) Unwrap() error { return e.err }

// Wrap 用已本地化的错误文本包装底层错误，同时保留 errors.Is / errors.As 匹配能力。
func Wrap(msg string, err error) error {
	if err == nil {
		return errors.New(msg)
	}
	return wrappedError{msg: msg, err: err}
}
