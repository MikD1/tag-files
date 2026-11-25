// tag-files-migrate is an external offline executable, never an application subcommand.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/mikd1/tag-files/app/internal/librarybinding"
	"github.com/mikd1/tag-files/app/internal/objectstore"
	"github.com/mikd1/tag-files/app/internal/storageprotocol"
	"github.com/mikd1/tag-files/app/internal/store"
	migrate "github.com/mikd1/tag-files/app/tools/migrate"
)

type endpoint struct {
	Endpoint, Region, AccessKeyFile, SecretKeyFile string
	Buckets                                        []string
}

// settings is config.json. Unknown fields are refused.
type settings struct {
	FFprobe                                                       string
	Source                                                        endpoint
	Database, Catalog, NotMigrated, SnapshotID, RollbackReference string
	Target                                                        endpoint
	TargetMetadata, Journal                                       string
	Budget                                                        migrate.Budget
	Exceptions                                                    []migrate.Exception
	PartSize, SinglePutLimit                                      int64
}

func readSecret(path string) (string, error) {
	f, e := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if e != nil {
		return "", e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 {
		return "", fmt.Errorf("credential file must be a private regular file")
	}
	b, e := io.ReadAll(io.LimitReader(f, 4097))
	if e != nil {
		return "", e
	}
	s := strings.TrimSuffix(string(b), "\n")
	if len(b) > 4096 || s == "" || strings.ContainsAny(s, "\x00\r\n") {
		return "", fmt.Errorf("invalid credential file")
	}
	return s, nil
}
func endpointConfig(e endpoint) (objectstore.Config, error) {
	a, err := readSecret(e.AccessKeyFile)
	if err != nil {
		return objectstore.Config{}, err
	}
	s, err := readSecret(e.SecretKeyFile)
	if err != nil {
		return objectstore.Config{}, err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return objectstore.Config{Endpoint: e.Endpoint, Region: e.Region, AccessKey: a, SecretKey: s, Bucket: "tag-files", HTTPClient: &http.Client{Timeout: 10 * time.Minute, Transport: transport}}, nil
}
func readSettings(path string) (settings, error) {
	var s settings
	f, e := os.Open(path)
	if e != nil {
		return s, e
	}
	defer f.Close()
	d := json.NewDecoder(io.LimitReader(f, 1<<20))
	d.DisallowUnknownFields()
	if e = d.Decode(&s); e != nil {
		return s, e
	}
	var more any
	if d.Decode(&more) != io.EOF {
		return s, fmt.Errorf("one config JSON object required")
	}
	return s, nil
}
func canonicalRoot(path string) (string, error) {
	abs, e := filepath.Abs(path)
	if e != nil {
		return "", e
	}
	tail := []string{}
	p := abs
	for {
		resolved, e := filepath.EvalSymlinks(p)
		if e == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return resolved, nil
		}
		if !errors.Is(e, os.ErrNotExist) {
			return "", e
		}
		parent := filepath.Dir(p)
		if parent == p {
			return "", e
		}
		tail = append(tail, filepath.Base(p))
		p = parent
	}
}
func within(parent, child string) (bool, error) {
	r, e := filepath.Rel(parent, child)
	if e != nil {
		return false, e
	}
	return r == "." || (!strings.HasPrefix(r, ".."+string(os.PathSeparator)) && r != ".."), nil
}

func rootsDisjoint(s settings) error {
	paths := []string{filepath.Dir(s.Database), s.Catalog, s.TargetMetadata, filepath.Dir(s.Journal)}
	for i, p := range paths {
		if p == "" || p == "." || s.Database == "" || s.Journal == "" {
			return fmt.Errorf("explicit source/catalog/target/journal paths required")
		}
		abs, e := canonicalRoot(p)
		if e != nil {
			return e
		}
		paths[i] = filepath.Clean(abs)
	}
	for i, a := range paths {
		for j, b := range paths {
			if i == j {
				continue
			}
			inside, e := within(a, b)
			if e != nil {
				return e
			}
			if inside {
				return fmt.Errorf("source, catalog, target and journal directories must be disjoint")
			}
		}
	}
	if s.NotMigrated == "" {
		return fmt.Errorf("explicit not-migrated list path required")
	}
	list, e := canonicalRoot(s.NotMigrated)
	if e != nil {
		return e
	}
	for _, root := range paths[:3] {
		inside, e := within(root, filepath.Clean(list))
		if e != nil {
			return e
		}
		if inside {
			return fmt.Errorf("the not-migrated list must be outside the source, catalog and target directories")
		}
	}
	return nil
}

func run(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("tag-files-migrate", flag.ContinueOnError)
	config := fs.String("config", "", "private configuration JSON")
	if len(args) < 1 {
		return fmt.Errorf("usage: tag-files-migrate {catalog|auto} -config settings.json")
	}
	command := args[0]
	if command != "catalog" && command != "auto" {
		return fmt.Errorf("unknown command %q; usage: tag-files-migrate {catalog|auto} -config settings.json", command)
	}
	if e := fs.Parse(args[1:]); e != nil {
		return e
	}
	if fs.NArg() != 0 || *config == "" {
		return fmt.Errorf("-config is required")
	}
	s, e := readSettings(*config)
	if e != nil {
		return e
	}
	if e = rootsDisjoint(s); e != nil {
		return e
	}
	if s.SnapshotID == "" || s.RollbackReference == "" {
		return fmt.Errorf("migration requires an explicit snapshot ID and rollback reference")
	}
	if command == "catalog" {
		summary, err := runCatalog(ctx, *config, s, nil)
		if summary != nil {
			if outputErr := json.NewEncoder(os.Stdout).Encode(summary); outputErr != nil {
				return errors.Join(err, outputErr)
			}
		}
		return err
	}
	report, err := runAutomatic(ctx, *config, s)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(report)
}

// target is the bound destination library opened for one auto run.
type target struct {
	db     *store.Store
	client *objectstore.Client
	pair   librarybinding.Pair
}

func (t *target) Close() error { return t.db.Close() }

func openTarget(ctx context.Context, s settings, targetConfig objectstore.Config) (*target, error) {
	if strings.TrimRight(strings.ToLower(s.Source.Endpoint), "/") == strings.TrimRight(strings.ToLower(s.Target.Endpoint), "/") {
		return nil, fmt.Errorf("source and destination S3 must be separate origins")
	}
	control, e := storageprotocol.NewClient(targetConfig.Endpoint, targetConfig.AccessKey, targetConfig.SecretKey, nil)
	if e != nil {
		return nil, e
	}
	identity, e := control.Identity(ctx)
	if e != nil {
		return nil, e
	}
	if identity.LibraryID == "" {
		c, e := objectstore.New(targetConfig)
		if e != nil {
			return nil, e
		}
		page, e := c.List(ctx, "", "", 1)
		if e != nil {
			return nil, e
		}
		mpus, e := c.ListMultipart(ctx, "")
		if e != nil {
			return nil, e
		}
		if len(page.Objects) > 0 || len(mpus) > 0 {
			return nil, fmt.Errorf("unbound target storage must be empty")
		}
	}
	db, e := store.Open(ctx, s.TargetMetadata)
	if e != nil {
		return nil, e
	}
	fail := func(e error) (*target, error) { db.Close(); return nil, e }
	pair, e := librarybinding.Ensure(ctx, db, control)
	if e != nil {
		return fail(e)
	}
	client, e := objectstore.New(targetConfig)
	if e != nil {
		return fail(e)
	}
	client, e = client.AtLibrary(pair.StorageID, pair.LibraryID, pair.VolumeID)
	if e != nil {
		return fail(e)
	}
	epoch, e := client.StorageEpoch(ctx)
	if e != nil {
		return fail(e)
	}
	client, e = client.AtEpoch(epoch)
	if e != nil {
		return fail(e)
	}
	return &target{db: db, client: client, pair: pair}, nil
}

func (t *target) applyConfig(s settings) migrate.ApplyConfig {
	return migrate.ApplyConfig{Journal: s.Journal, TargetID: t.pair.StorageID + "/" + t.pair.VolumeID, Exceptions: s.Exceptions, Budget: s.Budget, PartSize: s.PartSize, SinglePutLimit: s.SinglePutLimit, Capacity: func(ctx context.Context) (int64, int64, error) {
		capacity, e := t.client.Capacity(ctx)
		if e != nil {
			return 0, 0, e
		}
		if capacity.AvailableInodes == nil {
			return 0, 0, fmt.Errorf("destination inode capacity unavailable")
		}
		return capacity.AvailableBytes, *capacity.AvailableInodes, nil
	}}
}
func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if e := run(ctx, os.Args[1:]); e != nil {
		if errors.Is(e, context.Canceled) {
			fmt.Fprintln(os.Stderr, "migration interrupted at durable checkpoint")
		} else {
			fmt.Fprintln(os.Stderr, e)
		}
		os.Exit(1)
	}
}
