// release.go 管理开场着色器与噪声位图的按需懒编译及播完后的显式释放，保证不播时不分配、播完可全清。
package foxintro

import (
	"context"
	"errors"
	"fmt"
	"image"
	"log"
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"

	"plume/internal/ui/engines/backdrop/foxintro/shaders"
)

// 两批编译各自的标签，见 shaders.CompileLabeled。
const (
	compileLabelStart = "foxintro-compile-start"
	compileLabelLate  = "foxintro-compile-late"
)

type shaderBundle struct {
	fox          *foxVariant
	foxHead      *shader.Shader
	foxPix       *foxVariant
	compBgGl     *shader.Shader
	compSc       *shader.Shader
	pt           *shader.Shader
	blur         *shader.Shader
	bloomCombine *shader.Shader
	fin          *shader.Shader

	foxHeadU  foxUniformSet
	compBgGlU compBgGlUniformSet
	compScU   compScUniformSet
	ptU       ptUniformSet
	blurU     blurUniformSet
	finU      finUniformSet

	foxHeadValsPool sync.Pool

	late lateShaders
}

var (
	resourceMu      sync.Mutex
	cachedShaders   *shaderBundle
	noiseBitmapInst *ui.Bitmap
	emptyBitmapInst *ui.Bitmap
	compileShaderFn = shader.Compile

	// keepers 是正在后台使用缓存的人数，不为零时 ReleaseCachedResources 只记下 releaseWanted，用完再放。
	keepers       int
	releaseWanted bool
)

// lateShaders 记录第一批之外的后台准备进度，每份着色器缓存只做一次；done 关闭后才能读 err。
type lateShaders struct {
	once sync.Once
	done chan struct{}
	err  error
}

func (l *lateShaders) ready() bool {
	select {
	case <-l.done:
		return true
	default:
		return false
	}
}

// foxVariant 是开场后半段才用到的狐狸着色器，只创建播放器时先不编译；正式播放时由 PrecompileResources 在后台编好。
type foxVariant struct {
	name                       string
	src                        func() string
	hasPix, hasPixCut, hasBody bool

	once sync.Once
	sh   *shader.Shader
	u    foxUniformSet
	vals sync.Pool
	err  error
}

func (v *foxVariant) compile() error {
	v.once.Do(func() {
		if v.sh, v.err = compileShaderFn(v.src()); v.err != nil {
			v.err = fmt.Errorf("foxintro: compile %s shader: %w", v.name, v.err)
			return
		}
		v.u = bindUniformSet(v.sh, v.hasPix, v.hasPixCut, v.hasBody)
		v.vals.New = func() any { return v.sh.NewValues() }
	})
	return v.err
}

// compileLate 编译后半段才用到的狐狸着色器，可在任意协程重复调用。
func (b *shaderBundle) compileLate() error {
	return errors.Join(b.foxPix.compile(), b.fox.compile())
}

func compileBundle() (*shaderBundle, error) {
	b := &shaderBundle{late: lateShaders{done: make(chan struct{})}}
	var err error
	if b.foxHead, err = compileShaderFn(shaders.FoxHead()); err != nil {
		return nil, fmt.Errorf("foxintro: compile fox head shader: %w", err)
	}
	if b.compBgGl, err = compileShaderFn(shaders.CompBgGl); err != nil {
		return nil, fmt.Errorf("foxintro: compile comp bg/gl shader: %w", err)
	}
	if b.compSc, err = compileShaderFn(shaders.CompSc); err != nil {
		return nil, fmt.Errorf("foxintro: compile comp sc shader: %w", err)
	}
	if b.pt, err = compileShaderFn(shaders.Particles); err != nil {
		return nil, fmt.Errorf("foxintro: compile pt shader: %w", err)
	}
	if b.blur, err = compileShaderFn(shaders.Blur); err != nil {
		return nil, fmt.Errorf("foxintro: compile blur shader: %w", err)
	}
	if b.bloomCombine, err = compileShaderFn(shaders.BloomCombine); err != nil {
		return nil, fmt.Errorf("foxintro: compile bloom combine shader: %w", err)
	}
	if b.fin, err = compileShaderFn(shaders.Finish); err != nil {
		return nil, fmt.Errorf("foxintro: compile fin shader: %w", err)
	}

	b.fox = &foxVariant{name: "fox", src: shaders.FoxFull, hasPix: true, hasBody: true}
	b.foxPix = &foxVariant{name: "fox pix", src: shaders.FoxPixel, hasPixCut: true, hasBody: true}
	b.foxHeadU = bindUniformSet(b.foxHead, false, false, false)
	b.compBgGlU = bindCompBgGlUniforms(b.compBgGl)
	b.compScU = bindCompScUniforms(b.compSc)
	b.ptU = bindPtUniforms(b.pt)
	b.blurU = bindBlurUniforms(b.blur)
	b.finU = bindFinUniforms(b.fin)
	headShader := b.foxHead
	b.foxHeadValsPool = sync.Pool{New: func() any { return headShader.NewValues() }}
	return b, nil
}

func ensureShaders() (*shaderBundle, error) {
	resourceMu.Lock()
	defer resourceMu.Unlock()
	if cachedShaders != nil {
		return cachedShaders, nil
	}
	b, err := compileBundle()
	if err != nil {
		return nil, err
	}
	cachedShaders = b
	return cachedShaders, nil
}

func mustShaders() *shaderBundle {
	b, err := ensureShaders()
	if err != nil {
		panic(err)
	}
	return b
}

// CompileShaders 按需编译开场全部着色器并绑定 Uniform 句柄；
// 编译失败时返回错误且不残留半初始化缓存，供宿主降级跳过开场。
func CompileShaders() error {
	b, err := ensureShaders()
	if err != nil {
		return err
	}
	return b.compileLate()
}

// PrecompileResources 编译开场着色器并构建噪声图集，可以开演时才返回；ctx 取消时提前返回其错误。
// 开演要用的先等好，后半段才用到的两个最大的同时在后台编译；显卡驱动还要自己再编译一遍的平台（shaders.PrimesDriver）则等全部做完。
// 首次启动没有缓存时可能要好几秒，必须在后台协程调用；已经就绪时很快返回，可重复调用。
func PrecompileResources(ctx context.Context) error {
	var b *shaderBundle
	if err := shaders.CompileLabeled(ctx, compileLabelStart, func() (err error) {
		b, err = ensureShaders()
		return err
	}); err != nil {
		return err
	}
	// 因为开场放弃等待时会取消 ctx，而后台这部分要接着做完，下次启动才能马上开演，所以不跟着取消。
	b.late.once.Do(func() { go b.finishInBackground(context.WithoutCancel(ctx)) })
	_ = NoiseBitmap()
	_ = emptyTransparentBitmap()
	if err := shaders.WaitCompiles(ctx, compileLabelStart); err != nil || !shaders.PrimesDriver {
		return err
	}
	select {
	case <-b.late.done:
		return b.late.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (b *shaderBundle) finishInBackground(ctx context.Context) {
	defer close(b.late.done)
	err := shaders.CompileLabeled(ctx, compileLabelLate, b.compileLate)
	if err == nil {
		err = shaders.WaitCompiles(ctx, compileLabelLate)
	}
	if err == nil && shaders.PrimesDriver {
		// 即使开场已经放弃、资源已经释放，也接着做完：驱动会留下缓存，下次启动就能马上开演。
		keepResources(b)
		err = primeOwnShaders(ctx)
		dropResources()
	}
	if err != nil {
		// 编译失败的那只狐狸会画成空白，不必因此停住整段画面。
		log.Printf("fox intro late shaders: %v", err)
	}
	b.late.err = err
}

func primeOwnShaders(ctx context.Context) error {
	pl, err := TryNewPipeline(4, 4, 1)
	if err != nil {
		return err
	}
	return shaders.PrimeDriver(ctx, append(pl.startWarmups(), lateWarmups()...))
}

// FoxShader 返回按需编译的全功能毛绒狐狸 Kage 着色器。
func FoxShader() *shader.Shader {
	v := mustShaders().fox
	if err := v.compile(); err != nil {
		panic(err)
	}
	return v.sh
}

// CompBgGlShader 返回按需编译的背景光/玻璃光（bg+gl 合图）着色器。
func CompBgGlShader() *shader.Shader { return mustShaders().compBgGl }

// CompScShader 返回按需编译的主合成着色器。
func CompScShader() *shader.Shader { return mustShaders().compSc }

// PtShader 返回按需编译的光尘与像素块实例化着色器。
func PtShader() *shader.Shader { return mustShaders().pt }

// BlurShader 返回按需编译的 13 点泛光模糊着色器。
func BlurShader() *shader.Shader { return mustShaders().blur }

// BloomCombineShader 返回按需编译的四级泛光合图着色器。
func BloomCombineShader() *shader.Shader { return mustShaders().bloomCombine }

// FinShader 返回按需编译的收尾色调映射与透明输出着色器。
func FinShader() *shader.Shader { return mustShaders().fin }

// HasCachedResources 报告包级缓存中当前是否持有已编译着色器、噪声图集或空占位位图。
func HasCachedResources() bool {
	resourceMu.Lock()
	defer resourceMu.Unlock()
	return cachedShaders != nil || noiseBitmapInst != nil || emptyBitmapInst != nil
}

// ReleaseCachedResources 释放全部包级缓存的开场着色器、Uniform 句柄与噪声/占位位图，
// 供开场播放完毕销毁窗口后彻底回收内存；若后续重播，会在下次使用时按需重新构建。
func ReleaseCachedResources() {
	resourceMu.Lock()
	defer resourceMu.Unlock()
	if keepers > 0 {
		releaseWanted = true
		return
	}
	releaseLocked()
}

// keepResources 在后台使用缓存期间阻止释放；b 已经被释放过时，记下用完后要再清一次。
func keepResources(b *shaderBundle) {
	resourceMu.Lock()
	defer resourceMu.Unlock()
	keepers++
	releaseWanted = releaseWanted || cachedShaders != b
}

func dropResources() {
	resourceMu.Lock()
	defer resourceMu.Unlock()
	if keepers--; keepers == 0 && releaseWanted {
		releaseWanted = false
		releaseLocked()
	}
}

func releaseLocked() {
	cachedShaders = nil
	if noiseBitmapInst != nil {
		noiseBitmapInst.ReleasePixels()
		noiseBitmapInst = nil
	}
	if emptyBitmapInst != nil {
		emptyBitmapInst.ReleasePixels()
		emptyBitmapInst = nil
	}
}

func emptyTransparentBitmap() *ui.Bitmap {
	resourceMu.Lock()
	defer resourceMu.Unlock()
	if emptyBitmapInst == nil {
		emptyBitmapInst = ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 1, 1)))
	}
	return emptyBitmapInst
}
