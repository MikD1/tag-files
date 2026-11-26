package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	migrate "github.com/mikd1/tag-files/app/tools/migrate"
	"github.com/mikd1/tag-files/app/tools/migrate/progress"
	"golang.org/x/sys/unix"
)

// config.json lives at the root of the migration state. Docker supplies its
// host-side directory for messages; all writes use the mounted path.
func displayStatePath(config, path string) string {
	if host := os.Getenv("TAG_FILES_MIGRATION_STATE_PATH"); host != "" {
		relative, err := filepath.Rel(filepath.Dir(config), path)
		if err == nil {
			return filepath.Join(host, relative)
		}
	}
	return path
}

// Docker runs the CLI without a pseudo-terminal. The host passes the mode
// of its own stderr; native invocations inspect the actual output descriptor.
func terminalOutput(out io.Writer) bool {
	switch os.Getenv("TAG_FILES_MIGRATION_TTY") {
	case "0":
		return false
	case "1":
		return true
	}
	f, ok := out.(*os.File)
	if !ok {
		return false
	}
	_, err := unix.IoctlGetWinsize(int(f.Fd()), unix.TIOCGWINSZ)
	return err == nil
}

func migrationStep(ctx context.Context, config string, step int, out io.Writer, work func(context.Context) error) error {
	save := func(snapshot progress.Snapshot) error {
		return writePrivateJSON(filepath.Join(filepath.Dir(config), "progress.json"), snapshot)
	}
	ctx, finish, err := progress.Start(ctx, step, out, terminalOutput(out), save)
	if err != nil {
		return err
	}
	return errors.Join(work(ctx), finish())
}

func formatPlan(config string, s settings, catalog *catalogResult, space *migrate.Space, decisionsErr error) string {
	model, plan := catalog.manifest.Model, catalog.plan
	var archived, missing int
	for _, item := range model.Items {
		if !item.Valid {
			archived++
		} else if item.OriginalAvailability == "missing_primary" {
			missing++
		}
	}

	var b strings.Builder
	fmt.Fprintln(&b, "Migration plan")
	fmt.Fprintf(&b, "Items: %d old, %d to migrate (including %d without media, missing_media), %d not migrated (archive_only)\n", len(model.Items), len(model.Items)-archived, missing, archived)
	fmt.Fprintf(&b, "Old catalog: tags %d, item-tag links %d, collections %d, categories %d\n", len(model.Tags), len(model.Joins), len(model.Collections), len(model.Categories))
	fmt.Fprintf(&b, "Media to copy: files %d, bytes %d (%.3f GB)\n", plan.Migrated.TargetObjects, plan.Migrated.TargetBytes, float64(plan.Migrated.TargetBytes)/1e9)
	fmt.Fprintf(&b, "Not migrated: objects %d, bytes %d (%.3f GB)\n", plan.NotMigrated.Objects, plan.NotMigrated.Bytes, float64(plan.NotMigrated.Bytes)/1e9)
	for _, group := range slices.Sorted(maps.Keys(plan.NotMigrated.Groups)) {
		total := plan.NotMigrated.Groups[group]
		fmt.Fprintf(&b, "  %s: objects %d, bytes %d (%.3f GB)\n", group, total.Objects, total.Bytes, float64(total.Bytes)/1e9)
	}
	if plan.NotMigrated.DeleteMarkers > 0 {
		fmt.Fprintf(&b, "  Delete markers: %d (no bytes)\n", plan.NotMigrated.DeleteMarkers)
	}
	if space != nil {
		path := displayStatePath(config, space.Filesystem)
		fmt.Fprintf(&b, "free space on %s: required %d bytes (%.1f GB), available %d bytes (%.1f GB)\n", path, space.RequiredBytes, float64(space.RequiredBytes)/1e9, space.AvailableBytes, float64(space.AvailableBytes)/1e9)
	}
	var requiredDecisions int
	var unsupported bool
	for _, issue := range catalog.manifest.Issues {
		if issue.Code == "unknown_schema" {
			unsupported = true
		} else if issue.Blocking {
			requiredDecisions++
		}
	}
	fmt.Fprintf(&b, "Source issues: %d (requiring explicit decisions: %d)\n", plan.Issues, requiredDecisions)
	issuesPath := displayStatePath(config, filepath.Join(journalDir(s), "source-issues.json"))
	if unsupported {
		fmt.Fprintf(&b, "Unsupported legacy schema. Review %s and use a migration release that supports this schema.\n", issuesPath)
	} else if decisionsErr != nil {
		fmt.Fprintf(&b, "Review %s, record supported decisions in %s, then rerun the same command.\n", issuesPath, displayStatePath(config, config))
	}
	for _, bucket := range plan.LifecycleBuckets {
		fmt.Fprintf(&b, "Warning: bucket %s has lifecycle rules. Expiry of a migrated object stops migration.\n", bucket)
	}
	return b.String()
}
