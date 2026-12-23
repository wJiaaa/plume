// wrap.go 提供当前活动语言标签读取与保留底层错误链的本地化错误包装工具。
package locales

import (
	"errors"

	"github.com/egoist/mygo/i18n"
)

// ActiveLocale 返回当前应用已解析的界面语言标签（如 zh-Hans 或 en）。
func ActiveLocale() string {
	return i18n.Locale()
}

// Locale 返回该消息集绑定的语言标签（为空表示源语言 zh-Hans）。
func (m Messages) Locale() string {
	return m.locale
}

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
