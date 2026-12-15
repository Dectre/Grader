package manager

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	maxEntries = 2000
	maxPDF     = 32 << 20
	maxBatch   = 256 << 20
)

type PDFBatch struct {
	dir   string
	files []string
	bytes int
}

func NewPDFBatch(dir string) *PDFBatch { return &PDFBatch{dir: dir} }

// Rollback removes only files exclusively created by this request.
func (b *PDFBatch) Rollback() error {
	var result error
	for _, name := range b.files {
		result = errors.Join(result, os.Remove(name))
	}
	b.files = nil
	return result
}

func (b *PDFBatch) Count() int { return len(b.files) }

func (b *PDFBatch) Add(name string, src io.Reader) error {
	if !validComponent(name) || !strings.EqualFold(filepath.Ext(name), ".pdf") {
		return errors.New("invalid PDF filename")
	}
	if len(b.files) >= maxEntries {
		return errors.New("too many PDFs")
	}
	limit := min(maxPDF, maxBatch-b.bytes)
	data, err := io.ReadAll(io.LimitReader(src, int64(limit)+1))
	if err != nil {
		return err
	}
	if len(data) > limit {
		return errors.New("PDF exceeds file or batch limit")
	}
	if !bytes.HasPrefix(data, []byte("%PDF-")) || !bytes.HasSuffix(bytes.TrimSpace(data), []byte("%%EOF")) {
		return errors.New("missing PDF header or trailer")
	}
	dest := filepath.Join(b.dir, name)
	f, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	b.files = append(b.files, dest)
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		b.bytes += len(data)
	}
	return err
}

func (b *PDFBatch) AddZip(src io.ReaderAt, size int64) error {
	r, err := zip.NewReader(src, size)
	if err != nil {
		return err
	}
	if len(r.File) > maxEntries {
		return errors.New("too many ZIP entries")
	}
	for _, entry := range r.File {
		if entry.FileInfo().IsDir() || !strings.EqualFold(path.Ext(entry.Name), ".pdf") {
			continue
		}
		if !fs.ValidPath(entry.Name) || strings.Contains(entry.Name, "\\") || !entry.Mode().IsRegular() {
			return errors.New("invalid ZIP entry")
		}
		name := path.Base(entry.Name)
		if parent := path.Dir(entry.Name); parent != "." {
			name = path.Base(parent) + "__" + name
		}
		rc, err := entry.Open()
		if err != nil {
			return err
		}
		err = b.Add(name, rc)
		if closeErr := rc.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func SavePDFToDir(src io.Reader, dir, name string) error {
	b := NewPDFBatch(dir)
	if err := b.Add(name, src); err != nil {
		return errors.Join(err, b.Rollback())
	}
	return nil
}

func ImportZipToPDFs(zipPath, dir string) (int, error) {
	f, err := os.Open(zipPath)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	b := NewPDFBatch(dir)
	if err = b.AddZip(f, info.Size()); err != nil {
		return 0, errors.Join(err, b.Rollback())
	}
	return b.Count(), nil
}
