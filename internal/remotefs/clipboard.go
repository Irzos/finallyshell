package remotefs

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/pkg/sftp"
)

type stagedEntry struct {
	src, dst string
	info     fs.FileInfo
}

// ListDownloadEntries returns names and sizes without reading any file
// contents. Windows file managers need this metadata to accept a drop.
func ListDownloadEntries(ctx context.Context, c *sftp.Client, srcs []string) ([]Entry, error) {
	_, dirs, files, err := planStaging(ctx, c, srcs, ".")
	if err != nil {
		return nil, err
	}
	entries := make([]Entry, 0, len(dirs)+len(files))
	for _, d := range dirs {
		entries = append(entries, Entry{Name: filepath.ToSlash(d.dst), Mode: fs.ModeDir})
	}
	for _, f := range files {
		entries = append(entries, Entry{Name: filepath.ToSlash(f.dst), Size: f.info.Size(), Mode: f.info.Mode()})
	}
	return entries, nil
}

// StageClipboardFiles downloads a selection into a private, empty directory.
// It creates empty subdirectories and refuses to overwrite local names.
// The files come several at once, as Download's do.
func StageClipboardFiles(ctx context.Context, c *sftp.Client, srcs []string, dir string, measured func(int64), progress Progress) ([]string, error) {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	paths, dirs, files, err := planStaging(ctx, c, srcs, dir)
	if err != nil {
		return nil, err
	}
	var total int64
	for _, f := range files {
		total += f.info.Size()
	}
	measured(total)
	for _, d := range dirs {
		if err := stageClipboardConflict(os.Mkdir(d.dst, 0o755), d.src, d.dst); err != nil {
			return nil, err
		}
	}
	cnt := &counter{ctx: ctx, progress: progress}
	if err := eachFile(ctx, stop, files,
		func(f stagedEntry) string { return f.dst },
		func(f stagedEntry) int64 { return f.info.Size() },
		func(f stagedEntry) error {
			return stageClipboardConflict(downloadFile(c, f.src, f.dst, f.info, cnt, os.O_EXCL), f.src, f.dst)
		}); err != nil {
		return nil, err
	}
	return paths, nil
}

func planStaging(ctx context.Context, c *sftp.Client, srcs []string, dir string) (paths []string, dirs, files []stagedEntry, err error) {
	// What to make, in order: every name is checked, and the size known,
	// before the first byte comes.
	paths = make([]string, 0, len(srcs))
	for _, src := range srcs {
		if err := ctx.Err(); err != nil {
			return nil, nil, nil, err
		}
		dst, err := stageClipboardPath(dir, path.Base(src))
		if err != nil {
			return nil, nil, nil, err
		}
		fi, err := c.Stat(src)
		if err != nil {
			return nil, nil, nil, err
		}
		paths = append(paths, dst)
		switch {
		case fi.Mode().IsRegular():
			files = append(files, stagedEntry{src, dst, fi})
			continue
		case !fi.IsDir():
			return nil, nil, nil, &UnsupportedFileError{Path: src}
		}
		dirs = append(dirs, stagedEntry{src: src, dst: dst})
		subdirs, subfiles, err := listRemote(ctx, c, src)
		if err != nil {
			return nil, nil, nil, err
		}
		under := func(p string) (string, error) {
			rel, ok := strings.CutPrefix(p, src+"/")
			if !ok {
				return "", &UnsafeClipboardNameError{Name: p}
			}
			return stageClipboardPath(dst, rel)
		}
		for _, d := range subdirs {
			target, err := under(d)
			if err != nil {
				return nil, nil, nil, err
			}
			dirs = append(dirs, stagedEntry{src: d, dst: target})
		}
		for _, f := range subfiles {
			target, err := under(f.path)
			if err != nil {
				return nil, nil, nil, err
			}
			files = append(files, stagedEntry{f.path, target, f.info})
		}
	}
	return paths, dirs, files, nil
}

// stageClipboardConflict turns the error of making dst, the local copy of
// src, into a ClipboardNameConflictError when dst was there already.
func stageClipboardConflict(err error, src, dst string) error {
	var localErr *os.PathError
	if errors.Is(err, fs.ErrExist) && errors.As(err, &localErr) && localErr.Path == dst {
		return &ClipboardNameConflictError{Path: src}
	}
	return err
}

func stageClipboardPath(dir, rel string) (string, error) {
	local := filepath.FromSlash(rel)
	if !filepath.IsLocal(local) || rel == "." {
		return "", &UnsafeClipboardNameError{Name: rel}
	}
	if windowsNames {
		for _, part := range strings.Split(rel, "/") {
			if !WindowsNameOK(part) {
				return "", &WindowsNameError{rel}
			}
		}
	}
	return filepath.Join(dir, local), nil
}

// UnsafeClipboardNameError describes a remote name that cannot be staged safely.
type UnsafeClipboardNameError struct{ Name string }

func (e *UnsafeClipboardNameError) Error() string { return "unsafe remote file name: " + e.Name }

// ClipboardNameConflictError describes an entry whose local name is already in use.
type ClipboardNameConflictError struct{ Path string }

func (e *ClipboardNameConflictError) Error() string {
	return "conflicting clipboard file name: " + e.Path
}

// UnsupportedFileError describes a selection that is neither a file nor a folder.
type UnsupportedFileError struct{ Path string }

func (e *UnsupportedFileError) Error() string { return "unsupported remote file: " + e.Path }
