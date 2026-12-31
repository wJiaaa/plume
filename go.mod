module plume

go 1.27.4

tool github.com/egoist/mygo/cmd/mygo

require (
	github.com/ebitengine/purego v0.11.1
	github.com/egoist/mygo v1.0.0-beta.19
	github.com/egoist/mygo-tsx v0.0.0-20261220093749-6f10f026489e
	github.com/klauspost/compress v1.20.5
	github.com/klippa-app/go-pdfium v1.22.0
	github.com/tetratelabs/wazero v1.12.0
	github.com/wJiaaa/plume/pkg v1.0.0
	golang.org/x/crypto v0.59.0
	golang.org/x/image v0.46.0
	golang.org/x/net v0.63.0
	golang.org/x/sys v0.50.0
	golang.org/x/text v0.44.0
)

require (
	github.com/MoeForge/moego v0.1.0-alpha.3 // indirect
	github.com/MoeForge/moejs v0.1.1 // indirect
	github.com/ProtonMail/go-crypto v1.4.1 // indirect
	github.com/cloudflare/circl v1.6.3 // indirect
	github.com/go-text/typesetting v0.3.5 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/icza/bitio v1.1.0 // indirect
	github.com/jfreymuth/oggvorbis v1.0.6 // indirect
	github.com/jolestar/go-commons-pool/v2 v2.1.2 // indirect
	github.com/mewkiz/flac v1.0.14 // indirect
	github.com/mewkiz/pkg v0.0.0-20250417130911-3f050ff8c56d // indirect
	github.com/mewpkg/term v0.0.0-20241026122259-37a80af23985 // indirect
	github.com/tphakala/go-aac v0.7.1 // indirect
	github.com/tphakala/go-mp3 v0.4.0 // indirect
	github.com/tphakala/simd v1.16.0 // indirect
	github.com/ulikunitz/xz v0.5.15 // indirect
	go.digitalxero.dev/rpm v0.3.4 // indirect
)

replace github.com/wJiaaa/plume/pkg => ./pkg

// 临时指向 fork：适配 MyGo v1.0.0-beta.16 将 ui.NumberInput 返回值改为 *ui.NumberInputElement（见 egoist/mygo-tsx#5），
// 上游 egoist/mygo-tsx 合入后删除这行，改为直接升级 mygo-tsx。
replace github.com/egoist/mygo-tsx => github.com/wJiaaa/mygo-tsx v0.0.0-20261225072057-b8e203113542
