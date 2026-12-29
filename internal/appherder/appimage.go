package appherder

import (
	"context"
	"debug/elf"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/CalebQ42/squashfs"
	"github.com/alyraffauf/appherder/internal/updates"
)

// openAppImage exposes a type-2 AppImage's filesystem as an fs.FS. Supports
// SquashFS (in-process) and DwarFS (extracted via the runtime). Caller must
// invoke the returned closer to release resources.
func openAppImage(ctx context.Context, path string) (fs.FS, func(), error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, nil, fmt.Errorf("open AppImage %s: %w", path, err)
	}

	offset, err := fileSystemOffset(file)
	if err != nil {
		file.Close()
		return nil, nil, fmt.Errorf("read AppImage %s: %w", path, err)
	}

	if isDwarFS(file, offset) {
		file.Close()
		return openDwarFS(ctx, path)
	}

	if isSquashFS(file, offset) {
		return openSquashFS(file, offset)
	}

	// Not at the expected offset; try scanning forward.
	if scanned, ok := scanForSquashFS(file, offset); ok {
		return openSquashFS(file, scanned)
	}

	file.Close()
	return nil, nil, fmt.Errorf("read AppImage %s: unknown or unsupported filesystem", path)
}

func openSquashFS(file *os.File, offset int64) (fs.FS, func(), error) {
	reader, err := squashfs.NewReaderAtOffset(file, offset)
	if err != nil {
		file.Close()
		return nil, nil, fmt.Errorf("read SquashFS at offset %d: %w", offset, err)
	}
	return squashFS{root: &reader.FS}, func() { file.Close() }, nil
}

// squashFS adapts a squashfs reader to fs.FS, resolving symlinks on Open since
// the underlying reader returns them unfollowed. AppImages routinely symlink
// the root .desktop and .DirIcon into usr/share.
type squashFS struct {
	root *squashfs.FS
}

func (s squashFS) Open(name string) (fs.File, error) {
	file, err := s.root.OpenFile(name)
	if err != nil {
		return nil, err
	}
	for depth := 0; file.IsSymlink(); depth++ {
		if depth >= 40 {
			file.Close()
			return nil, fmt.Errorf("%s: too many levels of symbolic links", name)
		}
		next, ok := file.GetSymlinkFile().(*squashfs.File)
		file.Close()
		if !ok {
			return nil, fmt.Errorf("%s: broken symlink", name)
		}
		file = next
	}
	return file, nil
}

func (s squashFS) ReadDir(name string) ([]fs.DirEntry, error) { return s.root.ReadDir(name) }
func (s squashFS) Glob(pattern string) ([]string, error)      { return s.root.Glob(pattern) }
func (s squashFS) Stat(name string) (fs.FileInfo, error)      { return s.root.Stat(name) }

// fileSystemOffset returns the byte offset where the AppImage's payload
// filesystem begins, computed from the ELF section header table.
func fileSystemOffset(file io.ReaderAt) (int64, error) {
	var header [64]byte
	if _, err := file.ReadAt(header[:], 0); err != nil {
		return 0, fmt.Errorf("read ELF header: %w", err)
	}
	if header[0] != 0x7f || header[1] != 'E' || header[2] != 'L' || header[3] != 'F' {
		return 0, errors.New("not an AppImage (missing ELF header)")
	}

	// Type-1 AppImages use ISO 9660 instead of an appended filesystem.
	if header[8] == 'A' && header[9] == 'I' && header[10] == 1 {
		return 0, errors.New("type-1 AppImages are not supported")
	}

	var endian binary.ByteOrder = binary.LittleEndian
	if header[5] == 2 {
		endian = binary.BigEndian
	}

	// The payload starts after the section header table.
	switch header[4] {
	case 1: // 32-bit
		tableStart := int64(endian.Uint32(header[32:36]))
		entrySize := int64(endian.Uint16(header[46:48]))
		entryCount := int64(endian.Uint16(header[48:50]))
		return tableStart + entrySize*entryCount, nil
	case 2: // 64-bit
		tableStart := int64(endian.Uint64(header[40:48]))
		entrySize := int64(endian.Uint16(header[58:60]))
		entryCount := int64(endian.Uint16(header[60:62]))
		return tableStart + entrySize*entryCount, nil
	default:
		return 0, errors.New("unknown ELF class")
	}
}

// readerAt is the subset of io.ReaderAt used by filesystem detection helpers.
type readerAt interface {
	ReadAt([]byte, int64) (int, error)
}

// isSquashFS reports whether a SquashFS superblock begins at offset.
func isSquashFS(file readerAt, offset int64) bool {
	magic := make([]byte, 4)
	_, err := file.ReadAt(magic, offset)
	return err == nil && string(magic) == "hsqs"
}

// scanForSquashFS searches for a SquashFS superblock in 4096-byte steps over
// the next 64 MiB starting from offset. Returns the found position or false.
func scanForSquashFS(file readerAt, offset int64) (int64, bool) {
	const window = 64 * 1024 * 1024
	buf := make([]byte, 4096)
	for pos := offset; pos < offset+window; pos += 4096 {
		bytesRead, err := file.ReadAt(buf, pos)
		if err != nil {
			return 0, false
		}
		for i := range bytesRead - 4 {
			if buf[i] == 'h' && buf[i+1] == 's' && buf[i+2] == 'q' && buf[i+3] == 's' {
				return pos + int64(i), true
			}
		}
	}
	return 0, false
}

// listAppImages returns *.appimage files in dir, case-insensitive (the
// AppImage spec uses .AppImage, but .appimage is common).
func listAppImages(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var files []string
	for _, entry := range entries {
		if entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		if !strings.EqualFold(filepath.Ext(entry.Name()), ".appimage") {
			continue
		}
		files = append(files, filepath.Join(dir, entry.Name()))
	}
	sort.Strings(files)
	return files, nil
}

// findAppImagePath returns the full path of <appid>.appimage in dir, matching
// the extension case-insensitively, or "" when absent.
func findAppImagePath(dir, appid string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if strings.EqualFold(entry.Name(), appid+".appimage") {
			return filepath.Join(dir, entry.Name()), nil
		}
	}
	return "", nil
}

// openDwarFS extracts the DwarFS payload from an AppImage using dwarfsextract.
// It intentionally does not fall back to --appimage-extract, because that
// executes the AppImage runtime.
func openDwarFS(ctx context.Context, appimagePath string) (fs.FS, func(), error) {
	dir, err := os.MkdirTemp("", "appherder-dwarfs")
	if err != nil {
		return nil, nil, fmt.Errorf("create temp directory: %w", err)
	}
	cleanup := func() { os.RemoveAll(dir) }

	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	cmd, err := extractCommand(ctx, appimagePath, dir)
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		cleanup()
		return nil, nil, fmt.Errorf("extract DwarFS AppImage: %w\n%s", err, out)
	}

	return os.DirFS(dir), cleanup, nil
}

func extractCommand(ctx context.Context, appimagePath, destDir string) (*exec.Cmd, error) {
	extract, err := exec.LookPath("dwarfsextract")
	if err != nil {
		return nil, fmt.Errorf("find dwarfsextract: %w", err)
	}
	return exec.CommandContext(ctx, extract,
		"--input="+appimagePath,
		"--output="+destDir,
		"--pattern=**.desktop",
		"--pattern=**.png",
		"--pattern=**.svg",
		"--pattern=.DirIcon",
	), nil
}

// isDwarFS reports whether the payload at offset starts with the DwarFS magic.
func isDwarFS(file readerAt, offset int64) bool {
	magic := make([]byte, 6)
	_, err := file.ReadAt(magic, offset)
	return err == nil && string(magic) == "DWARFS"
}

// Discovery contains the review candidates for one local AppImage.
type Discovery struct {
	File       string
	Source     string
	Candidates []updates.GitHubCandidate
	Err        error
}

// Discover scans a file or a directory's immediate AppImages without adopting them.
func (a App) Discover(ctx context.Context, input string) ([]Discovery, error) {
	defaultPath := input == ""
	if defaultPath {
		input = a.AppImagesDir()
	}
	paths, err := discoveryPaths(input)
	if defaultPath && os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var results []Discovery
	for _, file := range paths {
		if ctx.Err() != nil {
			return results, ctx.Err()
		}
		results = append(results, a.discoverOne(ctx, file))
	}
	return results, nil
}

func discoveryPaths(input string) ([]string, error) {
	info, err := os.Stat(input)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return listAppImages(input)
	}
	if !strings.EqualFold(filepath.Ext(input), ".appimage") {
		return nil, fmt.Errorf("expected an AppImage or directory: %q", input)
	}
	return []string{input}, nil
}

func (a App) discoverOne(ctx context.Context, path string) Discovery {
	result := Discovery{File: path}
	arch, err := appImageArchitecture(path)
	if err != nil {
		result.Err = err
		return result
	}
	source, err := a.discoverySource(path)
	if err != nil {
		result.Err = err
		return result
	}
	if source != nil {
		result.Source = source.Kind()
		return result
	}

	family := updates.AppImageFamily(filepath.Base(path))
	if family != "" {
		result.Candidates, result.Err = updates.DiscoverGitHub(ctx, family, arch)
	}
	if len(result.Candidates) == 0 && result.Err == nil && updates.GitHubSearchFamily(family) == family {
		// A renamed image may still carry its publisher's application name.
		desktop, err := readEmbeddedDesktop(ctx, path)
		if err != nil {
			result.Err = err
		} else if desktop != nil {
			name, _ := desktop.Get(desktopEntrySection, "Name")
			if hint := updates.AppImageFamily(name); hint != "" && hint != family {
				result.Candidates, result.Err = updates.DiscoverGitHub(ctx, hint, arch)
			}
		}
	}
	return result
}

func (a App) discoverySource(file string) (updates.Source, error) {
	name := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
	if source, ok := a.config.Sources[name]; ok {
		managed, err := a.managesAppImage(file, name)
		if err != nil {
			return nil, err
		}
		if managed {
			return source.ToSource()
		}
	}
	return sourceFromELF(file)
}

func appImageArchitecture(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("expected a regular AppImage file")
	}
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()

	var magic [3]byte
	if _, err := file.ReadAt(magic[:], 8); err != nil || magic[0] != 'A' || magic[1] != 'I' || (magic[2] != 1 && magic[2] != 2) {
		return "", fmt.Errorf("invalid AppImage signature")
	}
	image, err := elf.NewFile(file)
	if err != nil {
		return "", err
	}
	// Use the installed image's architecture, including when running under emulation.
	switch image.Machine {
	case elf.EM_X86_64:
		return "x86_64", nil
	case elf.EM_386:
		return "i386", nil
	case elf.EM_AARCH64:
		return "aarch64", nil
	case elf.EM_ARM:
		return "armv7", nil
	case elf.EM_RISCV:
		if image.Class == elf.ELFCLASS64 {
			return "riscv64", nil
		}
	case elf.EM_LOONGARCH:
		if image.Class == elf.ELFCLASS64 {
			return "loongarch64", nil
		}
	case elf.EM_PPC64:
		if image.Data == elf.ELFDATA2LSB {
			return "ppc64le", nil
		}
	case elf.EM_S390:
		if image.Class == elf.ELFCLASS64 {
			return "s390x", nil
		}
	}
	return "", fmt.Errorf("unsupported AppImage architecture %s (%s)", image.Machine, image.Class)
}
