//go:build windows

package lsp

func assertProcessGone(int) error { return nil }
