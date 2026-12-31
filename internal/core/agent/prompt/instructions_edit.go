// instructions_edit.go 实现项目共用规范与本机个人项目规范的读取、并发指纹校验与防符号链接原子保存。
package prompt

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"plume/internal/core/commands/memory"
	"plume/internal/infra/storage/atomicfile"
)

const (
	personalInstructionDirName  = "prompt"
	personalInstructionSubDir   = "project-instructions"
	personalInstructionFileName = "PERSONAL.md"
	defaultSharedFilePerm       = os.FileMode(0o644)
	personalDirPerm             = os.FileMode(0o700)
	tempFileRandomBytes         = 6
)

var (
	// ErrInstructionConflict 表示保存前磁盘上的项目规范已被外部修改，拒绝覆盖。
	ErrInstructionConflict = errors.New("project instruction file changed on disk")
	// ErrInstructionSymlink 表示项目规范目标路径或其受控父目录为符号链接，拒绝跟随或替换。
	ErrInstructionSymlink = errors.New("project instruction path is a symlink")
	// ErrInstructionInvalidScope 表示传入了未知的项目规范作用域。
	ErrInstructionInvalidScope = errors.New("invalid project instruction scope")
	// ErrInstructionProjectRequired 表示缺少有效的项目工作目录。
	ErrInstructionProjectRequired = errors.New("project working directory is required")
	// ErrInstructionDataDirRequired 表示读写个人项目规范时缺少 Plume 数据目录。
	ErrInstructionDataDirRequired = errors.New("plume data directory is required")
)

// InstructionScope 标识项目规范的归属范围（项目成员共用或仅自己）。
type InstructionScope string

const (
	// InstructionScopeShared 表示随仓库共享的项目成员共用规范（如 AGENTS.md / PLUME.md）。
	InstructionScopeShared InstructionScope = "shared"
	// InstructionScopePersonal 表示仅保存在本机 Plume 数据目录中的个人项目规范。
	InstructionScopePersonal InstructionScope = "personal"
)

// ProjectInstructionDoc 表示单份可编辑项目规范的完整正文、落盘路径与并发校验指纹。
type ProjectInstructionDoc struct {
	Scope       InstructionScope `json:"scope"`
	Path        string           `json:"path"`
	Content     string           `json:"content"`
	Exists      bool             `json:"exists"`
	Fingerprint string           `json:"fingerprint"`
}

// ReadProjectInstructionInput 指定读取单份项目规范的作用域与目录上下文。
type ReadProjectInstructionInput struct {
	CWD     string
	DataDir string
	Scope   InstructionScope
}

// SaveProjectInstructionInput 指定保存单份项目规范的作用域、正文与载入时的内容指纹。
type SaveProjectInstructionInput struct {
	CWD                 string
	DataDir             string
	Scope               InstructionScope
	Content             string
	ExpectedFingerprint string
}

// instructionEditMu 串行化同进程内的项目规范读写，避免并发保存相互覆盖。
var instructionEditMu sync.Mutex

// PersonalProjectInstructionPath 返回指定工作区归属主仓后的本机个人规范文件路径。
func PersonalProjectInstructionPath(dataDir, cwd string) (string, error) {
	cleanDataDir := strings.TrimSpace(dataDir)
	if cleanDataDir == "" {
		return "", ErrInstructionDataDirRequired
	}
	canonical := memory.ResolveCanonicalProject(cwd)
	if canonical == "" {
		return "", ErrInstructionProjectRequired
	}
	key := memory.ProjectStorageKey(canonical)
	return filepath.Join(
		filepath.Clean(cleanDataDir),
		personalInstructionDirName,
		personalInstructionSubDir,
		key,
		personalInstructionFileName,
	), nil
}

// LoadPersonalProjectInstruction 读取供对话系统提示词使用的个人项目规范，跳过符号链接与空白文件并按 100 KiB 截断。
func LoadPersonalProjectInstruction(dataDir, cwd string) (ProjectInstruction, bool) {
	targetPath, err := PersonalProjectInstructionPath(dataDir, cwd)
	if err != nil {
		return ProjectInstruction{}, false
	}
	baseDir := filepath.Clean(strings.TrimSpace(dataDir))
	if err := verifyNoSymlinkUnderBase(baseDir, targetPath); err != nil {
		return ProjectInstruction{}, false
	}
	info, err := os.Lstat(targetPath)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return ProjectInstruction{}, false
	}
	f, err := os.Open(targetPath)
	if err != nil {
		return ProjectInstruction{}, false
	}
	raw, rErr := io.ReadAll(io.LimitReader(f, InstructionByteLimit+4096))
	_ = f.Close() // 只读句柄关闭错误不影响已读内容。
	if rErr != nil {
		return ProjectInstruction{}, false
	}
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return ProjectInstruction{}, false
	}
	displayPath := filepath.ToSlash(targetPath)
	return ProjectInstruction{
		Path:    displayPath,
		Content: truncateInstructionBytes(trimmed, displayPath),
	}, true
}

// ReadProjectInstruction 读取指定作用域的项目规范完整正文与指纹（不截断、不创建文件、不跟随符号链接）。
func ReadProjectInstruction(in ReadProjectInstructionInput) (ProjectInstructionDoc, error) {
	instructionEditMu.Lock()
	defer instructionEditMu.Unlock()

	switch in.Scope {
	case InstructionScopeShared:
		return readSharedProjectInstruction(in.CWD)
	case InstructionScopePersonal:
		return readPersonalProjectInstruction(in.DataDir, in.CWD)
	default:
		return ProjectInstructionDoc{}, ErrInstructionInvalidScope
	}
}

// SaveProjectInstruction 原子保存指定作用域的项目规范，校验并发指纹与符号链接安全，并保留共用文件既有权限。
func SaveProjectInstruction(in SaveProjectInstructionInput) (ProjectInstructionDoc, error) {
	instructionEditMu.Lock()
	defer instructionEditMu.Unlock()

	switch in.Scope {
	case InstructionScopeShared:
		return saveSharedProjectInstruction(in)
	case InstructionScopePersonal:
		return savePersonalProjectInstruction(in)
	default:
		return ProjectInstructionDoc{}, ErrInstructionInvalidScope
	}
}

// findFirstEditableInstructionInDir 专供编辑读写定位候选文件：与 LoadProjectInstructions 保持相同候选优先级，
// 但识别已存在的空常规文件（如被清空的 PLUME.md），避免往返编辑时漂移另建 AGENTS.md。
func findFirstEditableInstructionInDir(dir string) (foundInstruction, bool) {
	dirCanon, err := filepath.EvalSymlinks(dir)
	if err != nil {
		dirCanon = filepath.Clean(dir)
	}
	for _, rel := range instructionCandidates {
		if found, ok := inspectCandidateInstructionFile(dir, dirCanon, rel, 0); ok {
			return found, true
		}
	}
	return foundInstruction{}, false
}

func readSharedProjectInstruction(cwd string) (ProjectInstructionDoc, error) {
	rootDir := resolveSharedInstructionRoot(cwd)
	if rootDir == "" {
		return ProjectInstructionDoc{}, ErrInstructionProjectRequired
	}
	if found, ok := findFirstEditableInstructionInDir(rootDir); ok {
		return ProjectInstructionDoc{
			Scope:       InstructionScopeShared,
			Path:        filepath.Clean(found.Path),
			Content:     found.Content,
			Exists:      true,
			Fingerprint: fingerprintBytes(found.Raw),
		}, nil
	}
	defaultPath := filepath.Join(rootDir, defaultSharedInstructionFile)
	return readRegularDocOrEmpty(InstructionScopeShared, rootDir, defaultPath)
}

func readPersonalProjectInstruction(dataDir, cwd string) (ProjectInstructionDoc, error) {
	targetPath, err := PersonalProjectInstructionPath(dataDir, cwd)
	if err != nil {
		return ProjectInstructionDoc{}, err
	}
	baseDir := filepath.Clean(strings.TrimSpace(dataDir))
	return readRegularDocOrEmpty(InstructionScopePersonal, baseDir, targetPath)
}

func readRegularDocOrEmpty(scope InstructionScope, baseDir, targetPath string) (ProjectInstructionDoc, error) {
	emptyDoc := ProjectInstructionDoc{
		Scope: scope,
		Path:  filepath.Clean(targetPath),
	}
	if err := verifyNoSymlinkUnderBase(baseDir, targetPath); err != nil {
		if errors.Is(err, ErrInstructionSymlink) {
			return emptyDoc, nil
		}
		return ProjectInstructionDoc{}, err
	}
	info, err := os.Lstat(targetPath)
	if errors.Is(err, os.ErrNotExist) {
		return emptyDoc, nil
	}
	if err != nil {
		return ProjectInstructionDoc{}, err
	}
	if !info.Mode().IsRegular() {
		return emptyDoc, nil
	}
	raw, err := os.ReadFile(targetPath)
	if err != nil {
		return ProjectInstructionDoc{}, err
	}
	return ProjectInstructionDoc{
		Scope:       scope,
		Path:        filepath.Clean(targetPath),
		Content:     stripUTF8BOM(raw),
		Exists:      true,
		Fingerprint: fingerprintBytes(raw),
	}, nil
}

func saveSharedProjectInstruction(in SaveProjectInstructionInput) (ProjectInstructionDoc, error) {
	rootDir := resolveSharedInstructionRoot(in.CWD)
	if rootDir == "" {
		return ProjectInstructionDoc{}, ErrInstructionProjectRequired
	}
	targetPath := filepath.Join(rootDir, defaultSharedInstructionFile)
	if found, ok := findFirstEditableInstructionInDir(rootDir); ok {
		targetPath = filepath.Clean(found.Path)
	}
	if err := verifyNoSymlinkUnderBase(rootDir, targetPath); err != nil {
		return ProjectInstructionDoc{}, err
	}
	curFP, perm, err := inspectTargetForSave(targetPath, defaultSharedFilePerm)
	if err != nil {
		return ProjectInstructionDoc{}, err
	}
	if curFP != in.ExpectedFingerprint {
		return ProjectInstructionDoc{}, ErrInstructionConflict
	}
	data := []byte(in.Content)
	if err := writeAtomicWithPermNoSymlink(rootDir, targetPath, data, perm); err != nil {
		return ProjectInstructionDoc{}, err
	}
	return ProjectInstructionDoc{
		Scope:       InstructionScopeShared,
		Path:        targetPath,
		Content:     in.Content,
		Exists:      true,
		Fingerprint: fingerprintBytes(data),
	}, nil
}

func savePersonalProjectInstruction(in SaveProjectInstructionInput) (ProjectInstructionDoc, error) {
	targetPath, err := PersonalProjectInstructionPath(in.DataDir, in.CWD)
	if err != nil {
		return ProjectInstructionDoc{}, err
	}
	baseDir := filepath.Clean(strings.TrimSpace(in.DataDir))
	if err := verifyNoSymlinkUnderBase(baseDir, targetPath); err != nil {
		return ProjectInstructionDoc{}, err
	}
	curFP, _, err := inspectTargetForSave(targetPath, 0o600)
	if err != nil {
		return ProjectInstructionDoc{}, err
	}
	if curFP != in.ExpectedFingerprint {
		return ProjectInstructionDoc{}, ErrInstructionConflict
	}
	// 清空个人规范等于删除本机文件，不留空壳文件。
	if strings.TrimSpace(in.Content) == "" {
		if err := os.Remove(targetPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return ProjectInstructionDoc{}, err
		}
		return ProjectInstructionDoc{
			Scope: InstructionScopePersonal,
			Path:  targetPath,
		}, nil
	}
	if err := os.MkdirAll(filepath.Dir(targetPath), personalDirPerm); err != nil {
		return ProjectInstructionDoc{}, err
	}
	if err := verifyNoSymlinkUnderBase(baseDir, targetPath); err != nil {
		return ProjectInstructionDoc{}, err
	}
	data := []byte(in.Content)
	if err := atomicfile.WritePrivate(targetPath, data); err != nil {
		return ProjectInstructionDoc{}, err
	}
	return ProjectInstructionDoc{
		Scope:       InstructionScopePersonal,
		Path:        targetPath,
		Content:     in.Content,
		Exists:      true,
		Fingerprint: fingerprintBytes(data),
	}, nil
}

func inspectTargetForSave(targetPath string, defaultPerm os.FileMode) (string, os.FileMode, error) {
	info, err := os.Lstat(targetPath)
	if errors.Is(err, os.ErrNotExist) {
		return "", defaultPerm, nil
	}
	if err != nil {
		return "", defaultPerm, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", defaultPerm, ErrInstructionSymlink
	}
	if !info.Mode().IsRegular() {
		return "", defaultPerm, fmt.Errorf("project instruction target is not a regular file: %s", targetPath)
	}
	raw, err := os.ReadFile(targetPath)
	if err != nil {
		return "", defaultPerm, err
	}
	perm := info.Mode().Perm()
	if perm == 0 {
		perm = defaultPerm
	}
	return fingerprintBytes(raw), perm, nil
}

// verifyNoSymlinkUnderBase 检查从 baseDir 到 targetPath 相对路径下每一段已存在条目均非符号链接。
func verifyNoSymlinkUnderBase(baseDir, targetPath string) error {
	cleanBase := filepath.Clean(baseDir)
	cleanTarget := filepath.Clean(targetPath)
	rel, err := filepath.Rel(cleanBase, cleanTarget)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("instruction path escapes base directory: %s", targetPath)
	}
	if rel == "." {
		return nil
	}
	cur := cleanBase
	for _, seg := range strings.Split(filepath.ToSlash(rel), "/") {
		if seg == "" || seg == "." {
			continue
		}
		cur = filepath.Join(cur, seg)
		info, lErr := os.Lstat(cur)
		if errors.Is(lErr, os.ErrNotExist) {
			return nil
		}
		if lErr != nil {
			return lErr
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return ErrInstructionSymlink
		}
	}
	return nil
}

func writeAtomicWithPermNoSymlink(baseDir, targetPath string, data []byte, perm os.FileMode) (retErr error) {
	dir := filepath.Dir(targetPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmpPath, err := nextInstructionTempPath(targetPath)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	closed := false
	renamed := false
	defer func() {
		if renamed {
			return
		}
		if !closed {
			_ = f.Close() // 失败清理路径，错误由主返回路径承载。
		}
		_ = os.Remove(tmpPath) // 失败清理临时文件，目标文件未被修改。
	}()

	if n, wErr := f.Write(data); wErr != nil {
		return wErr
	} else if n != len(data) {
		return io.ErrShortWrite
	}
	if err := f.Sync(); err != nil {
		return err
	}
	closed = true
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpPath, perm); err != nil {
		return err
	}
	// 替换前再次确认路径链未在写临时文件期间被换成符号链接。
	if err := verifyNoSymlinkUnderBase(baseDir, targetPath); err != nil {
		return err
	}
	if err := atomicfile.RenameWithRetry(tmpPath, targetPath); err != nil {
		return err
	}
	renamed = true
	return nil
}

func nextInstructionTempPath(targetPath string) (string, error) {
	var buf [tempFileRandomBytes]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s.%s.tmp", targetPath, hex.EncodeToString(buf[:])), nil
}

func fingerprintBytes(raw []byte) string {
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func stripUTF8BOM(raw []byte) string {
	return string(bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF}))
}

// appendProjectInstructionSegments 将授权项目共用规范与用户个人项目规范依次追加至 S2 层（隔离会话自动抑制）。
func appendProjectInstructionSegments(segs []Segment, in CompileInput) []Segment {
	if in.IsolatedContext {
		return segs
	}
	for idx, pi := range in.ProjectInstructions {
		raw := strings.TrimSpace(pi.Content)
		if raw == "" {
			continue
		}
		segs = append(segs, Segment{
			ID:       fmt.Sprintf("projectInstructions:%d", idx),
			Layer:    LayerWorkspaceProject,
			Category: "conventions",
			Source:   SourceRef{ID: "project:" + pi.Path, Revision: in.Version.Epoch},
			Prov:     Provenance{Origin: "project_authorized", TrustLevel: "authorized_instruction", FilePath: pi.Path},
			RawText:  raw,
			Files:    []SectionFile{{Path: pi.Path, Chars: len([]rune(raw))}},
			Priority: 2,
		})
	}
	if in.PersonalProjectInstruction != nil {
		if raw := strings.TrimSpace(in.PersonalProjectInstruction.Content); raw != "" {
			path := strings.TrimSpace(in.PersonalProjectInstruction.Path)
			var files []SectionFile
			if path != "" {
				files = []SectionFile{{Path: path, Chars: len([]rune(raw))}}
			}
			segs = append(segs, Segment{
				ID:       "personalProjectInstructions",
				Layer:    LayerWorkspaceProject,
				Category: "conventions",
				Source:   SourceRef{ID: "project_personal:" + path, Revision: in.Version.Epoch},
				Prov:     Provenance{Origin: "user", TrustLevel: "authorized_instruction", FilePath: path},
				RawText:  raw,
				Files:    files,
				Priority: 2,
			})
		}
	}
	return segs
}
