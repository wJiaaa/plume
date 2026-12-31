//go:build !windows

package vault

// restrictToOwner 在 Unix 上不用做事：创建文件时的 0600 已经只留给当前用户。
func restrictToOwner(string) error { return nil }
