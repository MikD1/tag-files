package progress

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestProgressOutputAndCadence(t *testing.T) {
	for _, tty := range []bool{false, true} {
		t.Run(map[bool]string{false: "log", true: "terminal"}[tty], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var out bytes.Buffer
				var snapshots []Snapshot
				ctx, finish, err := Start(t.Context(), Copy, &out, tty, func(s Snapshot) error {
					snapshots = append(snapshots, s)
					return nil
				})
				if err != nil {
					t.Fatal(err)
				}
				meter := For(ctx, Copy)
				if meter == nil || For(ctx, Catalog) != nil {
					t.Fatal("wrong active step")
				}
				meter.SetTotal(2, 2e9)
				meter.Add(1, 1e9)
				time.Sleep(time.Minute)
				synctest.Wait()
				meter.Add(1, 1e9)
				if err := finish(); err != nil {
					t.Fatal(err)
				}
				const line = "[5/7] Copying media: 1/2 files, 1.0/2.0 GB (50%)"
				if got := strings.Count(out.String(), line); tty && got != 30 || !tty && got != 1 {
					t.Fatalf("unexpected periodic line count %d", got)
				}
				if len(snapshots) != 8 || snapshots[0].StepName != "Copying media" || snapshots[6].BytesDone != 1e9 {
					t.Fatalf("unexpected snapshots %+v", snapshots)
				}
				for i := 1; i <= 6; i++ {
					if diff := snapshots[i].UpdatedAt.Sub(snapshots[i-1].UpdatedAt); diff != 10*time.Second {
						t.Fatalf("progress heartbeat interval %v", diff)
					}
				}
				if !strings.HasPrefix(out.String(), "Step 5/7: Copying media\n") || !strings.Contains(out.String(), "2/2 files, 2.0/2.0 GB (100%)") || !strings.HasSuffix(out.String(), "\n") {
					t.Fatalf("missing header or final line %q", out.String())
				}
				if tty != strings.Contains(out.String(), "\r") {
					t.Fatal("wrong terminal mode")
				}
			})
		})
	}
}

func TestWindowUsesOnlySessionBytesAndDelaysETA(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var states []Snapshot
		ctx, finish, err := Start(t.Context(), Hash, io.Discard, false, func(s Snapshot) error { states = append(states, s); return nil })
		if err != nil {
			t.Fatal(err)
		}
		m := For(ctx, Hash)
		m.SetTotal(12, 1000)
		m.Restore(5, 500)
		for tick := 1; tick <= 15; tick++ {
			m.Add(0, 20)
			time.Sleep(2 * time.Second)
			synctest.Wait()
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if err := finish(); err != nil {
			t.Fatal(err)
		}
		for _, s := range states[:3] {
			if s.ETASeconds != nil {
				t.Fatal("ETA appeared in the warmup period")
			}
		}
		afterWarmup := states[3]
		if afterWarmup.RateBytesPerSecond != 10 || afterWarmup.ETASeconds == nil || *afterWarmup.ETASeconds != 20 || afterWarmup.BytesDone != 800 || afterWarmup.FilesDone != 5 {
			t.Fatalf("wrong rate or ETA after resume %+v", afterWarmup)
		}
		last := states[len(states)-1]
		if last.RateBytesPerSecond != 0 || last.ETASeconds != nil {
			t.Fatal("old activity still affects the moving window")
		}
	})
}

func TestUnknownTotalsAndOutputFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var out bytes.Buffer
		diskFull := errors.New("disk full")
		writes := 0
		ctx, finish, err := Start(t.Context(), Catalog, &out, true, func(Snapshot) error {
			writes++
			if writes == 2 {
				return diskFull
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		For(ctx, Catalog).Add(7, 2000)
		time.Sleep(10 * time.Second)
		synctest.Wait()
		if !strings.Contains(out.String(), "7 files, 2.0 kB") || strings.Contains(out.String(), "%") {
			t.Fatalf("unmeasured total %q", out.String())
		}
		if ctx.Err() == nil || !errors.Is(finish(), diskFull) {
			t.Fatal("output failure must reach the caller")
		}
	})
}
