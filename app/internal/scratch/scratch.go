// Package scratch owns bounded, isolated, disposable media attempts. S3 remains
// the durable input; a scratch file is never the only authoritative copy.
package scratch

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/mikd1/tag-files/app/internal/diskspace"
	"github.com/mikd1/tag-files/app/internal/domain"
	"github.com/mikd1/tag-files/app/internal/process"
	"github.com/mikd1/tag-files/app/internal/uploadprogress"
)

var ErrInsufficientStorage = errors.New("insufficient scratch storage")
var ErrInUse = errors.New("scratch is owned or has live attempts")

type Config struct {
	Root                   string
	MaxBytes, MinFreeBytes int64
}
type Manager struct {
	mu     sync.Mutex
	config Config
	lock   *os.File
	active map[string]*Attempt
	closed bool
}
type Attempt struct {
	Directory, Source, Output string
	manager                   *Manager
	sourceLimit, outputLimit  int64
	closed                    bool
	guard                     *os.File
	lifetime                  *process.Lifetime
	stopping                  bool
}

func Open(config Config) (*Manager, error) {
	if config.Root == "" || config.MaxBytes < 1 || config.MaxBytes > domain.MaxSafeInteger || config.MinFreeBytes < 0 {
		return nil, domain.Invalid("scratch", "Invalid scratch budget")
	}
	if err := os.MkdirAll(config.Root, 0700); err != nil {
		return nil, err
	}
	root, err := filepath.Abs(config.Root)
	if err != nil {
		return nil, err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	config.Root = root
	lock, err := os.OpenFile(filepath.Join(root, ".scratch.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return nil, ErrInUse
	}
	return &Manager{config: config, lock: lock, active: map[string]*Attempt{}}, nil
}

func (m *Manager) Begin(jobID string, generation, sourceLimit, outputLimit int64) (*Attempt, error) {
	if domain.ValidateUUID(jobID) != nil || generation < 1 || sourceLimit < 1 || outputLimit < 1 || sourceLimit > domain.MaxSafeInteger || outputLimit > domain.MaxSafeInteger {
		return nil, domain.Invalid("scratch", "Invalid media attempt")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, os.ErrClosed
	}
	if sourceLimit > m.config.MaxBytes || outputLimit > m.config.MaxBytes-sourceLimit {
		return nil, uploadprogress.Reason(ErrInsufficientStorage, "scratch_quota", sourceLimit+outputLimit, m.config.MaxBytes)
	}
	if err := m.check(sourceLimit + outputLimit); err != nil {
		return nil, err
	}
	directory := filepath.Join(m.config.Root, strings.ToLower(jobID), strconv.FormatInt(generation, 10)+"-"+domain.NewUUID())
	if err := os.MkdirAll(filepath.Dir(directory), 0700); err != nil {
		return nil, err
	}
	if err := os.Mkdir(directory, 0700); err != nil {
		return nil, err
	}
	a := &Attempt{Directory: directory, Source: filepath.Join(directory, "source.cache"), Output: filepath.Join(directory, "output.part"), manager: m, sourceLimit: sourceLimit, outputLimit: outputLimit}
	m.active[directory] = a
	return a, nil
}

// check counts retained caches plus reservations not yet materialized in files.
// statfs already excludes written bytes; charge only the outstanding portion
// against physical free space. Unknown/stale files are retained and budgeted.
type Usage struct {
	UsedBytes, ActiveBytes, ReservedBytes int64
	AllocatedActiveBytes                  int64
	QuotaBytes, MinFreeBytes              int64
	Space                                 diskspace.Snapshot
}

func (m *Manager) Stats() (Usage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return Usage{}, os.ErrClosed
	}
	return m.stats(0)
}

func (m *Manager) stats(extra int64) (Usage, error) {
	var used int64
	liveUsage := make(map[string]int64, len(m.active))
	liveAllocated := make(map[string]int64, len(m.active))
	entries := 0
	err := filepath.WalkDir(m.config.Root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		entries++
		if entries > 100000 {
			return ErrInsufficientStorage
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("unsafe scratch entry: %s", entry.Name())
		}
		if info.Size() > m.config.MaxBytes-used {
			if info.Size() <= math.MaxInt64-used {
				return uploadprogress.Reason(ErrInsufficientStorage, "scratch_quota", used+info.Size(), m.config.MaxBytes)
			}
			return ErrInsufficientStorage
		}
		used += info.Size()
		for directory, attempt := range m.active {
			if path == attempt.Source || path == attempt.Output {
				liveUsage[directory] += info.Size()
				liveAllocated[directory] += allocatedBytes(info)
			}
		}
		return nil
	})
	if err != nil {
		return Usage{}, err
	}
	outstanding := extra
	var activeBytes int64
	var activeAllocated int64
	for directory, a := range m.active {
		activeBytes += liveUsage[directory]
		activeAllocated += liveAllocated[directory]
		for _, file := range []struct {
			path  string
			limit int64
		}{{a.Source, a.sourceLimit}, {a.Output, a.outputLimit}} {
			info, err := os.Lstat(file.path)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return Usage{}, err
			}
			if err == nil && (!info.Mode().IsRegular() || info.Size() > file.limit) {
				return Usage{}, ErrInsufficientStorage
			}
		}
		remaining := a.sourceLimit + a.outputLimit - liveUsage[directory]
		if remaining > 0 {
			if remaining > m.config.MaxBytes-outstanding {
				return Usage{}, uploadprogress.Reason(ErrInsufficientStorage, "scratch_quota", used+outstanding+remaining, m.config.MaxBytes)
			}
			outstanding += remaining
		}
	}
	if outstanding > m.config.MaxBytes-used {
		return Usage{}, uploadprogress.Reason(ErrInsufficientStorage, "scratch_quota", used+outstanding, m.config.MaxBytes)
	}
	space, err := diskspace.Measure(m.config.Root)
	if err != nil {
		return Usage{}, err
	}
	return Usage{UsedBytes: used, ActiveBytes: activeBytes, AllocatedActiveBytes: activeAllocated, ReservedBytes: outstanding, QuotaBytes: m.config.MaxBytes, MinFreeBytes: m.config.MinFreeBytes, Space: space}, nil
}

func (m *Manager) check(extra int64) error {
	s, err := m.stats(extra)
	if err != nil {
		return err
	}
	physical := s.ReservedBytes + s.ActiveBytes - s.AllocatedActiveBytes
	if s.Space.AvailableBytes < s.MinFreeBytes || physical > s.Space.AvailableBytes-s.MinFreeBytes {
		if physical > math.MaxInt64-s.MinFreeBytes {
			return ErrInsufficientStorage
		}
		return uploadprogress.Reason(ErrInsufficientStorage, "scratch_space", physical+s.MinFreeBytes, s.Space.AvailableBytes)
	}
	if s.Space.AvailableInodes != nil && *s.Space.AvailableInodes < 4 {
		return uploadprogress.Reason(ErrInsufficientStorage, "scratch_inodes", 4, *s.Space.AvailableInodes)
	}
	return nil
}

func (a *Attempt) Check() error {
	m := a.manager
	m.mu.Lock()
	defer m.mu.Unlock()
	if a.closed || m.closed {
		return os.ErrClosed
	}
	return m.check(0)
}

// Close is called only after every local producer/reader has returned. It
// never removes another attempt or assumes an expired lease stopped a process.
func (a *Attempt) Close() error {
	m := a.manager
	m.mu.Lock()
	defer m.mu.Unlock()
	if a.closed {
		return nil
	}
	a.stopping = true
	if a.lifetime != nil {
		a.lifetime.Stop()
	}
	if a.guard != nil {
		if err := a.guard.Close(); err != nil {
			return err
		}
		a.guard = nil
	}
	// Closing our reference does not release a producer's inherited flock.
	// Refuse removal even if a buggy caller returned before it had stopped.
	guard, err := lockAttempt(a.Directory)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if guard != nil {
		defer guard.Close()
	}
	if err := os.RemoveAll(a.Directory); err != nil {
		return err
	}
	delete(m.active, a.Directory)
	a.closed = true
	_ = os.Remove(filepath.Dir(a.Directory)) // succeeds only when empty
	return nil
}
func (m *Manager) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil
	}
	if len(m.active) > 0 {
		return ErrInUse
	}
	// Never explicitly unlock the shared open-file description: an inherited
	// producer may still hold it after an application crash. Last close wins.
	m.closed = true
	return m.lock.Close()
}
