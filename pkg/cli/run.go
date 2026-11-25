package cli

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/startracex/wangpkg/pkg/concurrent"
	"github.com/startracex/wangpkg/pkg/execute"
	"github.com/startracex/wangpkg/pkg/filters"
	"github.com/startracex/wangpkg/pkg/npmconfig"
	"github.com/startracex/wangpkg/pkg/workspace"
	"github.com/urfave/cli/v2"
	"golang.org/x/sync/semaphore"
)

var RunCommand = &cli.Command{
	Name:      "run",
	Usage:     "Run a script defined in a package",
	ArgsUsage: "<script> [args...]",
	Flags: []cli.Flag{
		flagFilter,
		flagRecursive,
		flagWorkspaceRoot,
		flagParallel,
		flagConcurrency,
	},
	Action: func(ctx *cli.Context) error {
		cwd, err := os.Getwd()
		if err != nil {
			return err
		}
		return RunRun(cwd, RunOptions{
			Recursive:     ctx.Bool(flagRecursive.Name),
			WorkspaceRoot: ctx.Bool(flagWorkspaceRoot.Name),
			Filters:       ctx.StringSlice(flagFilter.Name),
			Args:          ctx.Args().Slice(),
			Parallel:      ctx.Bool(flagParallel.Name),
			Concurrency:   ctx.Int(flagConcurrency.Name),
		})
	},
}

type RunOptions struct {
	filters.Options
	Args        []string
	Concurrency int
	Parallel    bool
}

func RunRun(cwd string, opts RunOptions) error {
	if len(opts.Args) == 0 {
		return fmt.Errorf("missing script name")
	}
	runName := opts.Args[0]
	runArgs := opts.Args[1:]
	ws := workspace.New()
	if err := ws.FindPackages(cwd); err != nil {
		return err
	}
	ni, err := npmconfig.LoadMerged(npmconfig.LoadOptions{
		Cwd:      cwd,
		Location: npmconfig.LocationProject,
	})
	if err != nil {
		return err
	}

	filteredPackages := filters.Filter(filters.Options{
		Workspace:     ws,
		Filters:       opts.Filters,
		Recursive:     opts.Recursive,
		WorkspaceRoot: opts.WorkspaceRoot,
		Dir:           cwd,
		Nearby:        true,
	})
	if len(filteredPackages) == 0 {
		return fmt.Errorf("no packages found")
	}
	var layers [][]*workspace.Package
	if opts.Parallel {
		layers = [][]*workspace.Package{filteredPackages}
	} else {
		graph := ws.GraphWithin(filteredPackages)
		if cycle := graph.CycleNodes(); len(cycle) > 0 {
			fmt.Fprintln(os.Stderr, "warning:", cycleMessage(cycle))
		}
		layers = graph.Groups()
	}

	r := &execute.Executor{
		Workspace: ws,
		NpmINI:    ni,
	}
	return runLayers(layers, opts.Concurrency, func(ctx context.Context, pkg *workspace.Package) error {
		return r.RunScript(ctx, pkg, runName, runArgs...)
	})
}

// runLayers runs each layer concurrently, cancelling the rest of a layer on the first failure.
func runLayers[T any](layers [][]T, concurrency int, callback func(context.Context, T) error) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var weighted concurrent.Weighted
	if concurrency > 0 {
		weighted = semaphore.NewWeighted(int64(concurrency))
	}
	for _, layer := range layers {
		eg := &concurrent.ErrGroup{Context: ctx, Weighted: weighted}
		for _, item := range layer {
			eg.Delay(func() error {
				err := callback(ctx, item)
				if err != nil {
					cancel()
				}
				return err
			})
		}
		if err := eg.Wait(); err != nil {
			return err
		}
	}
	return nil
}

func cycleMessage(pkgs []*workspace.Package) string {
	names := make([]string, 0, len(pkgs))
	for _, pkg := range pkgs {
		names = append(names, pkg.Name)
	}
	sort.Strings(names)
	if len(names) > 5 {
		names = append(names[:5], "...")
	}
	return fmt.Sprintf("dependency cycle detected among %s, their order is undetermined", strings.Join(names, ", "))
}
