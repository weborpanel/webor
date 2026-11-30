package deploy

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Archive bomb / size limits for extract.
const (
	// Node/pnpm app trees often exceed 10k entries (symlinks included).
	MaxArchiveEntries      = 50_000
	MaxArchiveUncompressed = 500 * 1024 * 1024 // 500 MiB
)

// ExtractOptions controls archive unpack behaviour.
type ExtractOptions struct {
	// FlattenSingleTopDir lifts a lone top-level directory into dest (zip default).
	FlattenSingleTopDir bool
	// SkipPrefixes are directories relative to the deploy root that must not be written.
	SkipPrefixes []string
}

// DetectArchiveFormat returns zip|tar|tar.gz from the file name, or "".
func DetectArchiveFormat(name string) string {
	lower := strings.ToLower(strings.TrimSpace(name))
	switch {
	case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"):
		return "tar.gz"
	case strings.HasSuffix(lower, ".tar"):
		return "tar"
	case strings.HasSuffix(lower, ".zip"):
		return "zip"
	default:
		return ""
	}
}

// ExtractArchive unpacks archivePath into destDir using format (zip|tar|tar.gz).
func ExtractArchive(archivePath, destDir, format string, opt ExtractOptions) error {
	format = strings.ToLower(strings.TrimSpace(format))
	if format == "" {
		format = DetectArchiveFormat(archivePath)
	}
	switch format {
	case "zip":
		return ExtractZipOpts(archivePath, destDir, opt)
	case "tar":
		return ExtractTar(archivePath, destDir, opt)
	case "tar.gz", "tgz":
		return ExtractTarGz(archivePath, destDir, opt)
	default:
		return fmt.Errorf("unsupported archive format %q", format)
	}
}

// ExtractTar unpacks a plain tar into destDir.
func ExtractTar(tarPath, destDir string, opt ExtractOptions) error {
	f, err := os.Open(tarPath)
	if err != nil {
		return fmt.Errorf("open tar: %w", err)
	}
	defer f.Close()
	names, err := scanTarNames(f)
	if err != nil {
		return err
	}
	if _, err := f.Seek(0, 0); err != nil {
		return err
	}
	top := ""
	if opt.FlattenSingleTopDir {
		top = soleTopDir(names)
	}
	if err := extractTarReader(tar.NewReader(f), destDir, opt.SkipPrefixes, top); err != nil {
		return err
	}
	if opt.FlattenSingleTopDir {
		if err := flattenSingleTopDir(destDir, opt.SkipPrefixes); err != nil {
			return err
		}
	}
	return ensurePersistDirs(destDir, opt.SkipPrefixes)
}

// ExtractTarGz unpacks a gzip-compressed tar into destDir.
func ExtractTarGz(path, destDir string, opt ExtractOptions) error {
	names, err := scanTarGzNames(path)
	if err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open tar.gz: %w", err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("gzip: %w", err)
	}
	defer gz.Close()
	top := ""
	if opt.FlattenSingleTopDir {
		top = soleTopDir(names)
	}
	if err := extractTarReader(tar.NewReader(gz), destDir, opt.SkipPrefixes, top); err != nil {
		return err
	}
	if opt.FlattenSingleTopDir {
		if err := flattenSingleTopDir(destDir, opt.SkipPrefixes); err != nil {
			return err
		}
	}
	return ensurePersistDirs(destDir, opt.SkipPrefixes)
}

func scanTarNames(r io.Reader) ([]string, error) {
	tr := tar.NewReader(r)
	var names []string
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return names, nil
		}
		if err != nil {
			return nil, fmt.Errorf("tar: %w", err)
		}
		names = append(names, hdr.Name)
		if _, err := io.Copy(io.Discard, tr); err != nil {
			return nil, err
		}
	}
}

func scanTarGzNames(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open tar.gz: %w", err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, fmt.Errorf("gzip: %w", err)
	}
	defer gz.Close()
	return scanTarNames(gz)
}

func extractTarReader(tr *tar.Reader, destDir string, skip []string, top string) error {
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}
	destClean := filepath.Clean(destDir) + string(filepath.Separator)
	var entries int
	var total int64
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("tar: %w", err)
		}
		entries++
		if entries > MaxArchiveEntries {
			return fmt.Errorf("archive has too many entries (>%d)", MaxArchiveEntries)
		}
		name := filepath.Clean(hdr.Name)
		if name == "." || name == ".." || strings.HasPrefix(name, ".."+string(filepath.Separator)) {
			return fmt.Errorf("tar entry escapes destination: %q", hdr.Name)
		}
		if filepath.IsAbs(name) {
			return fmt.Errorf("tar entry absolute path: %q", hdr.Name)
		}
		// Drop drive-like or nested absolute forms.
		if strings.Contains(name, ":") {
			return fmt.Errorf("tar entry invalid path: %q", hdr.Name)
		}
		if entrySkipped(name, skip, top) {
			if hdr.Typeflag == tar.TypeReg || hdr.Typeflag == tar.TypeRegA {
				if _, err := io.Copy(io.Discard, tr); err != nil {
					return err
				}
			}
			continue
		}
		target := filepath.Join(destDir, name)
		if !strings.HasPrefix(filepath.Clean(target)+string(filepath.Separator), destClean) &&
			filepath.Clean(target) != filepath.Clean(destDir) {
			return fmt.Errorf("tar entry escapes destination: %q", hdr.Name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			total += hdr.Size
			if total > MaxArchiveUncompressed {
				return fmt.Errorf("archive uncompressed size exceeds %d bytes", MaxArchiveUncompressed)
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			mode := hdr.FileInfo().Mode().Perm()
			if mode == 0 {
				mode = 0o644
			}
			// Never create setuid/setgid/sticky from archives.
			mode &^= os.ModeSetuid | os.ModeSetgid | os.ModeSticky
			out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
			if err != nil {
				return err
			}
			n, err := io.Copy(out, io.LimitReader(tr, hdr.Size+1))
			closeErr := out.Close()
			if err != nil {
				return err
			}
			if n > hdr.Size {
				return fmt.Errorf("tar entry larger than header size: %q", hdr.Name)
			}
			if closeErr != nil {
				return closeErr
			}
		case tar.TypeSymlink:
			if err := writeTarSymlink(hdr.Name, hdr.Linkname, target, destDir, destClean); err != nil {
				return err
			}
		case tar.TypeLink:
			// Hardlinks can alias unexpected inodes; reject rather than invent copies.
			return fmt.Errorf("tar hardlinks are not allowed: %q", hdr.Name)
		default:
			// Skip other types (char devices, etc.).
			continue
		}
	}
	return nil
}

// writeTarSymlink creates a relative symlink under destDir. Absolute targets and
// links that resolve outside destDir are rejected (zip-slip style).
func writeTarSymlink(entryName, linkName, linkPath, destDir, destClean string) error {
	linkName = strings.TrimSpace(linkName)
	if linkName == "" {
		return fmt.Errorf("empty symlink target: %q", entryName)
	}
	if filepath.IsAbs(linkName) || strings.Contains(linkName, ":") {
		return fmt.Errorf("absolute symlink not allowed: %q -> %q", entryName, linkName)
	}
	resolved := filepath.Clean(filepath.Join(filepath.Dir(linkPath), linkName))
	if !strings.HasPrefix(resolved+string(filepath.Separator), destClean) &&
		resolved != filepath.Clean(destDir) {
		return fmt.Errorf("symlink escapes destination: %q -> %q", entryName, linkName)
	}
	if err := os.MkdirAll(filepath.Dir(linkPath), 0o755); err != nil {
		return err
	}
	_ = os.Remove(linkPath) // replace existing file/symlink at this path
	if err := os.Symlink(linkName, linkPath); err != nil {
		return fmt.Errorf("symlink %q: %w", entryName, err)
	}
	return nil
}
