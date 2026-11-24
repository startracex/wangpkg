package cli

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Masterminds/semver/v3"
	"github.com/startracex/wangpkg/pkg/filters"
	"github.com/startracex/wangpkg/pkg/lockfile"
	"github.com/startracex/wangpkg/pkg/versioning"
	"github.com/startracex/wangpkg/pkg/workspace"
	"github.com/urfave/cli/v2"
)

var VersionCommand = &cli.Command{
	Name:      "version",
	Usage:     "Bump versions and update the ranges of dependent packages",
	ArgsUsage: "[patch|minor|major|premajor|preminor|prepatch|prerelease|<version>]",
	Flags: []cli.Flag{
		flagFilter,
		flagRecursive,
		flagWorkspaceRoot,
		versionFlagPreid,
		versionFlagCascade,
	},
	Action: func(ctx *cli.Context) error {
		cwd, err := os.Getwd()
		if err != nil {
			return err
		}
		args := ctx.Args()
		if args.Len() > 1 {
			return fmt.Errorf("expected at most one bump or version argument")
		}
		return RunVersion(cwd, VersionOptions{
			Filters:       ctx.StringSlice(flagFilter.Name),
			Recursive:     ctx.Bool(flagRecursive.Name),
			WorkspaceRoot: ctx.Bool(flagWorkspaceRoot.Name),
			Bump:          args.First(),
			Preid:         ctx.String(versionFlagPreid.Name),
			Dependents:    ctx.String(versionFlagCascade.Name),
		})
	},
}

// VersionOptions controls the version command.
type VersionOptions struct {
	Bump           string
	Dependents     string
	Preid          string
	Filters        []string
	IncludePrivate bool
	Recursive      bool
	WorkspaceRoot  bool
}

// RunVersion bumps the selected packages and updates the ranges of the packages that depend on them.
func RunVersion(cwd string, opts VersionOptions) error {
	ws := workspace.New()
	if err := ws.FindPackages(cwd); err != nil {
		return err
	}

	selected := filters.Filter(filters.Options{
		Workspace:     ws,
		Filters:       opts.Filters,
		Recursive:     opts.Recursive,
		WorkspaceRoot: opts.WorkspaceRoot,
		Dir:           cwd,
		Nearby:        true,
	})
	if len(selected) == 0 {
		return fmt.Errorf("no package selected")
	}
	if opts.Bump == "" {
		return printVersions(selected)
	}

	planOpts, err := opts.planOptions()
	if err != nil {
		return err
	}
	plan, err := versioning.BuildPlan(ws, selected, planOpts)
	if err != nil {
		return err
	}
	if plan.IsEmpty() {
		return fmt.Errorf("nothing to bump: the selected packages are already up to date")
	}
	for _, warning := range plan.Warnings {
		fmt.Fprintln(os.Stderr, "warning:", warning)
	}

	printPlan(plan)

	if _, err := plan.Apply(); err != nil {
		return err
	}
	if _, err := plan.SyncLockfile(filepath.Join(ws.Root().Dir, lockfile.LockfileName)); err != nil {
		return err
	}
	return nil
}

func (o VersionOptions) planOptions() (versioning.Options, error) {
	opts := versioning.Options{
		Preid:      o.Preid,
		Dependents: versioning.BumpPatch,
	}
	if bump, ok := versioning.ParseBump(o.Bump); ok {
		if bump == versioning.BumpNone {
			return opts, fmt.Errorf("invalid bump %q", o.Bump)
		}
		opts.Bump = bump
	} else {
		explicit, err := semver.StrictNewVersion(strings.TrimPrefix(o.Bump, "v"))
		if err != nil {
			return opts, fmt.Errorf("invalid bump or version %q", o.Bump)
		}
		opts.Explicit = explicit
	}
	if o.Dependents != "" {
		bump, ok := versioning.ParseBump(o.Dependents)
		if !ok {
			return opts, fmt.Errorf("invalid --cascade value %q", o.Dependents)
		}
		opts.Dependents = bump
	}
	return opts, nil
}

func printVersions(pkgs []*workspace.Package) error {
	if len(pkgs) == 1 {
		fmt.Println(pkgs[0].Version)
		return nil
	}
	var maxLen int
	for _, p := range pkgs {
		maxLen = max(maxLen, len(p.Name))
	}
	for _, p := range pkgs {
		fmt.Printf("%s %s\n", p.Name+strings.Repeat(" ", maxLen-len(p.Name)), p.Version)
	}
	return nil
}

func printPlan(plan *versioning.Plan) {
	for _, c := range plan.Changes {
		if c.VersionChanged() {
			fmt.Printf("%s %s → %s\n", c.Pkg.Name, c.From, c.To)
		} else {
			fmt.Printf("%s %s\n", c.Pkg.Name, c.Pkg.Version)
		}
		for _, alias := range slices.Sorted(maps.Keys(c.RangeUpdates)) {
			fmt.Printf("  %s → %s\n", alias, c.RangeUpdates[alias])
		}
	}
}
