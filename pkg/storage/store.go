package storage

import (
	"archive/tar"
	"context"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/startracex/wangpkg/pkg/concurrent"
	"github.com/startracex/wangpkg/pkg/httputil"
	"github.com/startracex/wangpkg/pkg/manifest"
	"github.com/startracex/wangpkg/pkg/osutil"
)

// Storage keeps downloaded package contents on disk, addressed by integrity.
type Storage struct {
	results   concurrent.CallGroup[*FileMap]
	Transport http.RoundTripper
	Dir       string
}

// New returns a storage rooted at dir, fetching tarballs through transport.
func New(dir string, transport http.RoundTripper) *Storage {
	return &Storage{Dir: dir, Transport: transport}
}

// getIndexPath returns where the file map of a package is cached.
func (s *Storage) getIndexPath(hash string) string {
	return filepath.Join(s.Dir, "index", chunkPath(hash, []int{2, 2}))
}

// getChunkPath returns where the content of a file is stored.
func (s *Storage) getChunkPath(hash string) string {
	return filepath.Join(s.Dir, "chunk", chunkPath(hash, []int{2, 2}))
}

// getTempPath returns the directory used while extracting a tarball.
func (s *Storage) getTempPath() string {
	return filepath.Join(s.Dir, "tmp")
}

// IntegrityOf returns the sha512 Subresource Integrity digest of data.
func IntegrityOf(data []byte) manifest.Integrity {
	sum := sha512.Sum512(data)
	return manifest.Integrity("sha512-" + base64.StdEncoding.EncodeToString(sum[:]))
}

// FetchArtifact returns the file map of a distribution, downloading and extracting the tarball on a cache miss.
func (s *Storage) FetchArtifact(d manifest.Dist) (*FileMap, error) {
	ctx := concurrent.WithCallGroupToken(context.Background())
	return s.results.DoContext(ctx, d.Integrity.String(), func() (*FileMap, error) {
		if fm, ok, err := s.loadCachedFileMap(d.Integrity); err != nil {
			return nil, err
		} else if ok {
			return fm, nil
		}

		req, err := http.NewRequest(http.MethodGet, d.Tarball, nil)
		if err != nil {
			return nil, fmt.Errorf("build tarball request for %s: %w", d.Tarball, err)
		}
		resp, err := httputil.CheckResponse(s.Transport.RoundTrip(req))
		if err != nil {
			if errors.Is(err, httputil.ErrOffline) {
				return nil, fmt.Errorf("offline mode: tarball %s is not in the store", d.Tarball)
			}
			return nil, fmt.Errorf("download tarball %s: %w", d.Tarball, err)
		}
		defer func() { _ = resp.Body.Close() }()

		return s.extractAndIndex(d, resp.Body)
	})
}

// ForgetArtifact releases the in-memory file map of a distribution once its files are materialized.
func (s *Storage) ForgetArtifact(d manifest.Dist) {
	s.results.Forget(d.Integrity.String())
}

// ImportArtifact stores a local or already-downloaded tarball under d.Integrity.
func (s *Storage) ImportArtifact(d manifest.Dist, r io.Reader) (*FileMap, error) {
	ctx := concurrent.WithCallGroupToken(context.Background())
	return s.results.DoContext(ctx, d.Integrity.String(), func() (*FileMap, error) {
		if fm, ok, err := s.loadCachedFileMap(d.Integrity); err != nil {
			return nil, err
		} else if ok {
			return fm, nil
		}
		return s.extractAndIndex(d, r)
	})
}

// IngestTarball extracts a tarball whose integrity is not known yet.
func (s *Storage) IngestTarball(tarballURL string, r io.Reader) (*FileMap, manifest.Integrity, error) {
	h := sha512.New()
	pm, err := s.extractFiles(io.TeeReader(r, h))
	if err != nil {
		return nil, "", fmt.Errorf("extract tarball %s: %w", tarballURL, err)
	}

	integrity := manifest.Integrity("sha512-" + base64.StdEncoding.EncodeToString(h.Sum(nil)))
	fm := newFileMap(pm, manifest.Dist{Tarball: tarballURL, Integrity: integrity})
	if err := s.writeIndex(integrity, fm); err != nil {
		return nil, "", err
	}
	return fm, integrity, nil
}

// GitDir returns the checkout directory for a resolved git commit.
func (s *Storage) GitDir(commit string) string {
	return filepath.Join(s.Dir, "git", commit)
}

func (s *Storage) loadCachedFileMap(integrity manifest.Integrity) (*FileMap, bool, error) {
	ihex, err := integrity.Hex()
	if err != nil {
		return nil, false, fmt.Errorf("decode integrity %s: %w", integrity, err)
	}
	fm, err := readFileMap(s.getIndexPath(ihex))
	if err == nil {
		return fm, true, nil
	}
	return nil, false, nil
}

func (s *Storage) extractAndIndex(d manifest.Dist, body io.Reader) (*FileMap, error) {
	tmpDir, err := s.ensureTempDir()
	if err != nil {
		return nil, err
	}

	pm := new(PathMap[File])
	if err := verifiedReadTar(d.Integrity, body, s.newEntryWriter(pm, tmpDir)); err != nil {
		return nil, fmt.Errorf("extract tarball %s: %w", d.Tarball, err)
	}

	fm := newFileMap(pm, d)
	if err := s.writeIndex(d.Integrity, fm); err != nil {
		return nil, err
	}
	return fm, nil
}

func (s *Storage) extractFiles(body io.Reader) (*PathMap[File], error) {
	tmpDir, err := s.ensureTempDir()
	if err != nil {
		return nil, err
	}

	pm := new(PathMap[File])
	if err := readTar(body, s.newEntryWriter(pm, tmpDir)); err != nil {
		return nil, err
	}
	return pm, nil
}

func (s *Storage) writeIndex(integrity manifest.Integrity, fm *FileMap) error {
	ihex, err := integrity.Hex()
	if err != nil {
		return fmt.Errorf("decode integrity %s: %w", integrity, err)
	}
	indexFilePath := s.getIndexPath(ihex)
	if err := os.MkdirAll(filepath.Dir(indexFilePath), 0o755); err != nil {
		return fmt.Errorf("create index dir for %s: %w", integrity, err)
	}
	if err := writeFileMap(indexFilePath, fm); err != nil {
		return fmt.Errorf("write index %s: %w", indexFilePath, err)
	}
	return nil
}

// RealPath returns where the content identified by an integrity is stored.
func (s *Storage) RealPath(i manifest.Integrity) (string, error) {
	ihex, err := i.Hex()
	if err != nil {
		return "", fmt.Errorf("decode integrity %s: %w", i, err)
	}
	return s.getChunkPath(ihex), nil
}

// LoadFileMap reads the cached file map of an already stored package.
func (s *Storage) LoadFileMap(i manifest.Integrity) (*FileMap, error) {
	ihex, err := i.Hex()
	if err != nil {
		return nil, fmt.Errorf("decode integrity %s: %w", i, err)
	}
	filePath := s.getIndexPath(ihex)
	fm, err := readFileMap(filePath)
	if err != nil {
		return nil, fmt.Errorf("read file map %s: %w", filePath, err)
	}
	return fm, nil
}

// ensureTempDir creates the staging directory used while extracting a tarball.
func (s *Storage) ensureTempDir() (string, error) {
	dir := s.getTempPath()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create temp dir %s: %w", dir, err)
	}
	return dir, nil
}

// copyBufferSize is the buffer shared by every entry of a tarball, so io.CopyBuffer does not allocate one per file.
const copyBufferSize = 32 << 10

// safeEntryName reports whether a tar entry name stays inside the package directory.
func safeEntryName(name string) bool {
	if name == "" || strings.ContainsRune(name, '\\') {
		return false
	}
	clean := path.Clean(name)
	return clean != "." && fs.ValidPath(clean)
}

// newEntryWriter returns the tar entry handler that stores each file as a content-addressed chunk and records it in the file map.
func (s *Storage) newEntryWriter(pm *PathMap[File], tmpDir string) func(*tar.Header, *tar.Reader) error {
	buf := make([]byte, copyBufferSize)
	return func(tarHeader *tar.Header, tarReader *tar.Reader) error {
		if tarHeader.Typeflag != tar.TypeReg {
			return skip
		}

		name := tarHeader.Name
		if !safeEntryName(name) {
			return fmt.Errorf("unsafe tar entry %q", name)
		}
		tmpFile, err := os.CreateTemp(tmpDir, "tmp-*")
		if err != nil {
			return fmt.Errorf("create temp file in %s: %w", tmpDir, err)
		}

		tmpName := tmpFile.Name()
		renameDone := false
		closeDone := false
		defer func() {
			if !closeDone {
				_ = tmpFile.Close()
			}
			if !renameDone {
				_ = os.Remove(tmpName)
			}
		}()

		fh := sha512.New()
		if _, err := io.CopyBuffer(io.MultiWriter(tmpFile, fh), tarReader, buf); err != nil {
			return fmt.Errorf("extract file %s: %w", name, err)
		}
		hashsum := fh.Sum(nil)
		pm.Set(name, File{
			Size:      tarHeader.Size,
			Mode:      tarHeader.Mode,
			Integrity: manifest.Integrity("sha512-" + base64.StdEncoding.EncodeToString(hashsum)),
		})

		// No fsync: chunks are immutable and only appear through an atomic rename, so a crash leaves at most an unreferenced temp file.
		if err := tmpFile.Close(); err != nil {
			return fmt.Errorf("close %s: %w", name, err)
		}
		closeDone = true

		chunkFilePath := s.getChunkPath(hex.EncodeToString(hashsum))
		if err := os.MkdirAll(filepath.Dir(chunkFilePath), 0o755); err != nil {
			return fmt.Errorf("create chunk dir for %s: %w", name, err)
		}
		// Content-addressed: identical files (e.g. LICENSE) are often stored already, and Windows fails renaming onto an existing path.
		if err := osutil.MoveFileIfAbsent(tmpName, chunkFilePath); err != nil {
			return fmt.Errorf("store %s: %w", name, err)
		}
		renameDone = true
		return nil
	}
}
