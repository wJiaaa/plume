//go:build !windows

// codepage_other.go 在非 Windows 平台返回零开销直通解码配置。
package sandbox

func defaultCodepageCodec() codepageCodec {
	return codepageCodec{}
}
