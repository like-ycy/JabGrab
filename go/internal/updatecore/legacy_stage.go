package updatecore

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

var legacyStageName = regexp.MustCompile(`^\.update-stage-[0-9]{1,10}$`)
var errRecentLegacyDownload = errors.New("旧版下载仍可能进行中")

const legacyDownloadTimeout = 30 * time.Minute

// Old journals record the extracted root in New, but omit the staging directory.
func cleanLegacyOperation(op operation) error {
	if op.Stage != "" || !filepath.IsAbs(op.Target) || !filepath.IsAbs(op.New) {
		return nil
	}
	parent := filepath.Dir(op.Target)
	rel, err := filepath.Rel(parent, op.New)
	name, payload, ok := strings.Cut(filepath.ToSlash(rel), "/")
	if err != nil || !ok || !legacyStageName.MatchString(name) || name == filepath.Base(op.Target) || !safeRelative(payload) {
		return nil
	}
	return cleanLegacyStage(parent, name, payload, nil)
}

// Once the old helper has removed its journal, only a completed download
// matching this project's signed catalog can be attributed to the updater.
func (s *Service) cleanLegacyDownloads() (retry bool) {
	if _, err := os.Lstat(filepath.Join(s.opts.DataDir, "transaction.json")); !os.IsNotExist(err) {
		return false
	}
	s.mu.Lock()
	index := s.index
	s.mu.Unlock()
	byParent := make(map[string][]Asset)
	for _, d := range s.defs() {
		releases := index.Components[d.ID]
		if len(releases) == 0 {
			continue
		}
		target, err := s.target(d, s.locate(d))
		if err != nil || !filepath.IsAbs(target) {
			continue
		}
		parent := filepath.Dir(target)
		for _, r := range releases {
			if asset, ok := r.Assets[runtime.GOOS+"/"+runtime.GOARCH]; ok {
				byParent[parent] = append(byParent[parent], asset)
			}
		}
	}
	for parent, assets := range byParent {
		entries, err := os.ReadDir(parent)
		if err != nil { // an optional component may never have been installed
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() && legacyStageName.MatchString(entry.Name()) {
				err := cleanLegacyStage(parent, entry.Name(), "", assets)
				if errors.Is(err, errRecentLegacyDownload) {
					retry = true
				} else if err != nil {
					s.logf("清理旧更新包失败：%v", err)
				}
			}
		}
	}
	return retry
}

func cleanLegacyStage(parent, name, payload string, assets []Asset) error {
	path := filepath.Join(parent, name)
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return nil
	}
	stage, err := os.OpenRoot(path)
	if err != nil {
		return err
	}
	defer stage.Close()
	opened, err := stage.Stat(".")
	if err != nil || !os.SameFile(opened, info) {
		return err
	}
	archive, err := stage.Lstat("package.zip")
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !archive.Mode().IsRegular() {
		return nil
	}
	if payload == "" {
		// Before extraction, a live old downloader also looks like a ZIP-only
		// directory. Its download context allows up to 30 minutes.
		if time.Since(archive.ModTime()) < legacyDownloadTimeout {
			return errRecentLegacyDownload
		}
		payload, err = legacyArchivePayload(stage, archive.Size(), assets)
		if err != nil || payload == "" {
			return err
		}
	}
	// The old helper moved the payload out. A flat package leaves only the
	// ZIP; a wrapped package also leaves its empty product directory.
	entries, err := fs.ReadDir(stage.FS(), ".")
	if err != nil {
		return err
	}
	wrapper := filepath.Dir(filepath.FromSlash(payload))
	wrapped := false
	for _, entry := range entries {
		if entry.Name() == "package.zip" {
			continue
		}
		if !entry.IsDir() || entry.Name() != wrapper {
			return nil
		}
		children, err := fs.ReadDir(stage.FS(), wrapper)
		if err != nil || len(children) != 0 {
			return err
		}
		wrapped = true
	}
	if wrapped {
		if err := stage.Remove(wrapper); err != nil {
			return err
		}
	}
	current, err := stage.Lstat("package.zip")
	if err != nil || !os.SameFile(archive, current) {
		return err
	}
	if err := stage.Remove("package.zip"); err != nil {
		return err
	}
	// Windows cannot remove the directory while our own root handle is open.
	if err := stage.Close(); err != nil {
		return err
	}
	return os.Remove(path)
}

func legacyArchivePayload(stage *os.Root, size int64, assets []Asset) (string, error) {
	var digest string
	for _, a := range assets {
		if a.Size != size {
			continue
		}
		if digest == "" {
			f, err := stage.Open("package.zip")
			if err != nil {
				return "", err
			}
			defer f.Close()
			hash := sha256.New()
			if _, err := io.Copy(hash, f); err != nil {
				return "", err
			}
			digest = hex.EncodeToString(hash.Sum(nil))
		}
		if strings.EqualFold(a.SHA256, digest) {
			return a.Root, nil
		}
	}
	return "", nil
}
