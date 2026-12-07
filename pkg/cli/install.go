package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/gookit/color"
	"github.com/startracex/ciinfo"
	"github.com/startracex/wangpkg/pkg/auth"
	"github.com/startracex/wangpkg/pkg/constants"
	"github.com/startracex/wangpkg/pkg/deps"
	"github.com/startracex/wangpkg/pkg/execute"
	"github.com/startracex/wangpkg/pkg/filters"
	"github.com/startracex/wangpkg/pkg/httputil"
	"github.com/startracex/wangpkg/pkg/install"
	"github.com/startracex/wangpkg/pkg/lockfile"
	"github.com/startracex/wangpkg/pkg/manifest"
	"github.com/startracex/wangpkg/pkg/npmconfig"
	"github.com/startracex/wangpkg/pkg/npmini"
	"github.com/startracex/wangpkg/pkg/platform"
	"github.com/startracex/wangpkg/pkg/progress"
	"github.com/startracex/wangpkg/pkg/resolve"
	"github.com/startracex/wangpkg/pkg/specifier"
	"github.com/startracex/wangpkg/pkg/storage"
	"github.com/startracex/wangpkg/pkg/workspace"
	"github.com/urfave/cli/v2"
	"golang.org/x/sync/semaphore"
	"golang.org/x/term"
)

var InstallCommand = &cli.Command{
	Name:      "install",
	Aliases:   []string{"i", "add"},
	Usage:     "Install packages",
	ArgsUsage: "[specifier...]",
	Flags: []cli.Flag{
		flagFilter,
		flagRecursive,
		flagWorkspaceRoot,
		flagDev,
		flagOptional,
		flagPeer,
		flagProd,
		flagOs,
		flagArch,
		flagLibc,
		flagConcurrency,
		flagLocked,
		flagNoPeer,
		flagUpdate,
		flagLatest,
		flagOffline,
	},
	Action: func(ctx *cli.Context) error {
		cwd, err := os.Getwd()
		if err != nil {
			return err
		}
		args := ctx.Args().Slice()
		return RunInstall(cwd, InstallOptions{
			Recursive:     ctx.Bool(flagRecursive.Name),
			WorkspaceRoot: ctx.Bool(flagWorkspaceRoot.Name),
			Filters:       ctx.StringSlice(flagFilter.Name),
			Args:          args,
			OS:            ctx.String(flagOs.Name),
			Arch:          ctx.String(flagArch.Name),
			Libc:          ctx.String(flagLibc.Name),
			Concurrency:   ctx.Int(flagConcurrency.Name),
			Locked:        ctx.Bool(flagLocked.Name),
			NoPeer:        ctx.Bool(flagNoPeer.Name),
			Dev:           ctx.Bool(flagDev.Name),
			Optional:      ctx.Bool(flagOptional.Name),
			Peer:          ctx.Bool(flagPeer.Name),
			Prod:          ctx.Bool(flagProd.Name),
			Update:        ctx.Bool(flagUpdate.Name),
			Latest:        ctx.Bool(flagLatest.Name),
			Offline:       ctx.Bool(flagOffline.Name),
		})
	},
}

type InstallOptions struct {
	filters.Options
	Args        []string
	OS          string
	Arch        string
	Libc        string
	Concurrency int
	Locked      bool
	NoPeer      bool
	Dev         bool
	Optional    bool
	Peer        bool
	Prod        bool
	Update      bool
	Latest      bool
	Offline     bool
}

func RunInstall(cwd string, opts InstallOptions) error {
	if opts.Locked && opts.Latest {
		return fmt.Errorf("cannot use --latest with --locked")
	}
	if opts.Locked && opts.Update {
		return fmt.Errorf("cannot use --update with --locked")
	}
	if opts.Offline && opts.Latest {
		return fmt.Errorf("cannot use --offline with --latest")
	}
	if opts.Offline && opts.Update {
		return fmt.Errorf("cannot use --offline with --update")
	}
	if opts.Latest {
		opts.Update = true
	}

	start := time.Now()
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
	sd, err := storeDir(ni)
	if err != nil {
		return err
	}

	baseLockfile, err := lockfile.Load(ws)
	if err != nil {
		return err
	}

	targetLockfile := lockfile.New(ws)

	if !opts.Update && !opts.Latest && len(opts.Args) == 0 && install.UpToDate(ws, baseLockfile) {
		fmt.Printf("Already up to date in %s\n", time.Since(start).Truncate(time.Millisecond))
		return nil
	}

	currentPlatform := platform.New(opts.OS, opts.Arch, opts.Libc)
	for _, p := range ws.Packages() {
		warnings, err := p.Manifest.DevEngines.Check(currentPlatform)
		if err != nil {
			return err
		}
		for _, w := range warnings {
			fmt.Printf("%s: %s\n", p.Rel, w)
		}
	}

	// The packages whose manifests may be modified: in `add` mode only the selected (Nearby) packages, otherwise all workspace packages (no-op).
	pkgs := ws.Packages()
	packageAliases := make(map[*workspace.Package][]string)
	var updateAliases map[string]struct{}
	if opts.Update {
		packageAliases, updateAliases, err = prepareUpdate(cwd, ws, opts)
		if err != nil {
			return err
		}
	} else if len(opts.Args) > 0 {
		if opts.Locked {
			return fmt.Errorf("cannot specify packages when using --locked")
		}

		specifiers, err := errSliceMap(opts.Args, specifier.Parse)
		if err != nil {
			return err
		}
		for i, spec := range specifiers {
			specifiers[i], err = ensureAddSpecifierAlias(cwd, spec)
			if err != nil {
				return err
			}
		}

		pkgs = filters.Filter(filters.Options{
			Workspace:     ws,
			Filters:       opts.Filters,
			Recursive:     opts.Recursive,
			WorkspaceRoot: opts.WorkspaceRoot,
			Dir:           cwd,
			Nearby:        true,
		})
		mode := deps.NewMode(opts.Dev, opts.Optional, opts.Peer, opts.Prod)
		modeExplicit := opts.Dev || opts.Optional || opts.Peer || opts.Prod
		addedAliases := sliceMap(specifiers, func(s specifier.Specifier) string {
			return s.Alias()
		})
		for _, pkg := range pkgs {
			for _, spec := range specifiers {
				depMode := mode
				if !modeExplicit {
					if existing := pkg.Manifest.DependencyMode(spec.Alias()); existing != 0 {
						depMode = existing
					}
				}
				pkg.SetDependency(spec.Alias(), spec.String(), depMode)
			}
			packageAliases[pkg] = addedAliases
		}
	}

	r := execute.Executor{Workspace: ws, NpmINI: ni}
	if err := r.RunPre("install", pkgs...); err != nil {
		return err
	}

	bars := newInstallProgress()
	if bars != nil {
		defer bars.view.Close()
	}

	rt := auth.NewTransport(ni, nil)
	if opts.Offline {
		rt = httputil.OfflineTransport()
	}

	resolver := &resolve.Resolver{
		NpmINI:    ni,
		Transport: rt,
		DocumentsCache: manifest.NewDocumentCache(
			512,
			filepath.Join(sd, "tmp"),
			24*time.Hour,
			!opts.Update,
			opts.Offline,
		),
		Lockfile:       baseLockfile,
		Workspace:      ws,
		Weighted:       semaphore.NewWeighted(int64(max(1, opts.Concurrency))),
		Store:          storage.New(sd, rt),
		Locked:         opts.Locked,
		PreferLockfile: true,
		NoPeer:         opts.NoPeer,
		Offline:        opts.Offline,
		Update:         opts.Update,
		Latest:         opts.Latest,
		UpdateAliases:  updateAliases,
		OnResolve: func(*resolve.ResolveResult) {
			bars.bumpResolved()
		},
	}
	nodes, err := resolver.ResolveWorkspace()
	if err != nil {
		return err
	}
	bars.beginInstall(countInstallNodes(nodes))
	installer := &install.Installer{
		Store:          resolver.Store,
		Lockfile:       targetLockfile,
		Workspace:      ws,
		Weighted:       resolver.Weighted,
		Platform:       currentPlatform,
		Locked:         opts.Locked,
		Latest:         opts.Latest,
		PackageAliases: packageAliases,
		Previous:       baseLockfile,
		OnInstall: func(*install.InstallResult) {
			bars.bumpInstalled()
		},
	}

	if _, err := installer.InstallWorkspace(nodes); err != nil {
		return err
	}
	if err := installer.Save(); err != nil {
		return err
	}
	if !opts.Update && !opts.Latest && len(opts.Args) == 0 {
		if err := install.SaveState(ws); err != nil {
			return err
		}
	}

	if err := r.RunPost("install", pkgs...); err != nil {
		return err
	}
	if bars != nil {
		bars.view.Close()
	}
	fmt.Printf("Done in %s\n", time.Since(start).Truncate(time.Millisecond))
	return nil
}

func prepareUpdate(cwd string, ws *workspace.Workspace, opts InstallOptions) (map[*workspace.Package][]string, map[string]struct{}, error) {
	packageAliases := make(map[*workspace.Package][]string)
	updateAliases := make(map[string]struct{})

	selected := filters.Filter(filters.Options{
		Workspace:     ws,
		Filters:       opts.Filters,
		Recursive:     opts.Recursive,
		WorkspaceRoot: opts.WorkspaceRoot,
		Dir:           cwd,
		Nearby:        len(opts.Args) > 0 || len(opts.Filters) > 0,
	})

	specifiers, err := errSliceMap(opts.Args, specifier.Parse)
	if err != nil {
		return nil, nil, err
	}

	requested := make(map[string]specifier.Specifier, len(specifiers))
	saveRanges := false
	for _, spec := range specifiers {
		requested[spec.Alias()] = spec
		updateAliases[spec.Alias()] = struct{}{}
		if rs, ok := spec.(*specifier.RegistrySpecifier); ok && rs.Version != "" {
			saveRanges = true
		}
	}

	for _, pkg := range selected {
		var aliases []string
		if len(requested) == 0 {
			aliases = dependencyAliases(pkg)
			if opts.Latest {
				for _, alias := range aliases {
					updateAliases[alias] = struct{}{}
				}
			}
		} else {
			for alias, spec := range requested {
				mode := pkg.Manifest.DependencyMode(alias)
				if mode == 0 {
					continue
				}
				aliases = append(aliases, alias)
				if !opts.Latest {
					if rs, ok := spec.(*specifier.RegistrySpecifier); ok && rs.Version != "" {
						pkg.SetDependency(alias, rs.Version, mode)
					}
				}
			}
		}
		if (opts.Latest || saveRanges) && len(aliases) > 0 {
			packageAliases[pkg] = aliases
		}
	}

	for alias := range requested {
		found := false
		for _, pkg := range selected {
			if pkg.Manifest.DependencyMode(alias) != 0 {
				found = true
				break
			}
		}
		if !found {
			return nil, nil, fmt.Errorf("%s is not a dependency", alias)
		}
	}

	if opts.Latest && len(requested) == 0 {
		return packageAliases, updateAliases, nil
	}
	if len(requested) == 0 {
		return packageAliases, nil, nil
	}
	return packageAliases, updateAliases, nil
}

func dependencyAliases(pkg *workspace.Package) []string {
	meta := pkg.DependenciesMeta(deps.ModeDev | deps.ModeOptional | deps.ModePeer | deps.ModeProd)
	aliases := make([]string, 0, len(meta))
	for alias := range meta {
		aliases = append(aliases, alias)
	}
	return aliases
}

func errSliceMap[T, R any](s []T, f func(T) (R, error)) ([]R, error) {
	if s == nil {
		return nil, nil
	}
	result := make([]R, 0, len(s))
	for _, s := range s {
		value, err := f(s)
		if err != nil {
			return nil, err
		}
		result = append(result, value)
	}
	return result, nil
}

func sliceMap[T, R any](s []T, f func(T) R) []R {
	if s == nil {
		return nil
	}
	result := make([]R, 0, len(s))
	for _, s := range s {
		value := f(s)
		result = append(result, value)
	}
	return result
}

func storeDir(n *npmini.NpmINI) (string, error) {
	dir, ok := n.Get("store-dir")
	if !ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, constants.UserConfigDirName, "store")
	}
	return dir, nil
}

// ensureAddSpecifierAlias fills a missing alias so package.json keys are never empty, preferring the target package.json name for local link/file directories.
func ensureAddSpecifierAlias(cwd string, spec specifier.Specifier) (specifier.Specifier, error) {
	if spec.Alias() != "" {
		return spec, nil
	}

	switch v := spec.(type) {
	case *specifier.LinkSpecifier:
		alias, err := localPackageAlias(cwd, v.Path)
		if err != nil {
			return nil, err
		}
		return v.WithAlias(alias), nil
	case *specifier.FileSpecifier:
		path := v.Path
		if !filepath.IsAbs(path) {
			path = filepath.Join(cwd, path)
		}
		info, err := os.Stat(path)
		if err != nil {
			return nil, fmt.Errorf("stat %s: %w", v.Path, err)
		}
		if info.IsDir() {
			alias, err := localPackageAlias(cwd, v.Path)
			if err != nil {
				return nil, err
			}
			return v.WithAlias(alias), nil
		}
	}

	alias := specifier.DefaultAlias(spec)
	if alias == "" {
		return nil, fmt.Errorf("cannot determine dependency name for %s; use name@%s", spec, spec)
	}
	return specifier.WithAlias(spec, alias), nil
}

func localPackageAlias(cwd, rel string) (string, error) {
	dir := rel
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(cwd, dir)
	}
	m, err := manifest.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		fallback := specifier.DefaultAlias(&specifier.LinkSpecifier{Path: rel})
		if fallback == "" {
			return "", fmt.Errorf("read package.json in %s: %w", rel, err)
		}
		return fallback, nil
	}
	if m.Name == "" {
		fallback := specifier.DefaultAlias(&specifier.LinkSpecifier{Path: rel})
		if fallback == "" {
			return "", fmt.Errorf("package in %s has no name", rel)
		}
		return fallback, nil
	}
	return m.Name, nil
}

type installProgress struct {
	view      *progress.Progress
	resolved  *progress.Bar
	installed *progress.Bar
}

func newInstallProgress() *installProgress {
	ci := ciinfo.GetInfo()
	if ci.IsCI || !term.IsTerminal(int(os.Stdout.Fd())) {
		return nil
	}
	resolved := &progress.Bar{
		Label: "Resolved",
		Spin:  true,
		Print: paint(color.FgGreen),
	}
	installed := &progress.Bar{
		Label: "Installed",
		Print: paint(color.FgCyan),
	}
	view := progress.New(progress.Options{Writer: os.Stdout})
	view.Start()
	view.Set(resolved)
	return &installProgress{view: view, resolved: resolved, installed: installed}
}

func (p *installProgress) bumpResolved() {
	if p == nil {
		return
	}
	p.resolved.Value.Add(1)
}

func (p *installProgress) bumpInstalled() {
	if p == nil {
		return
	}
	p.installed.Value.Add(1)
}

func (p *installProgress) beginInstall(total int) {
	if p == nil {
		return
	}
	p.resolved.Lock()
	p.resolved.Spin = false
	p.resolved.Unlock()
	if total <= 0 {
		p.view.Set(p.resolved)
		return
	}
	p.installed.Total = int64(total)
	p.view.Set(p.resolved, p.installed)
}

func paint(c color.Color) func(string) string {
	return func(s string) string { return c.Sprint(s) }
}

func countInstallNodes(nodes map[*workspace.Package]map[string]*resolve.ResolvedNode) int {
	seen := make(map[string]struct{})
	var walk func(*resolve.ResolvedNode)
	walk = func(n *resolve.ResolvedNode) {
		if n == nil || n.Specifier == nil {
			return
		}
		key := n.Specifier.String()
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		for _, dep := range n.Dependencies {
			walk(dep)
		}
	}
	for _, pkgNodes := range nodes {
		for _, n := range pkgNodes {
			walk(n)
		}
	}
	return len(seen)
}
