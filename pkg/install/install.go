package install

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/startracex/wangpkg/pkg/concurrent"
	"github.com/startracex/wangpkg/pkg/constants"
	"github.com/startracex/wangpkg/pkg/deps"
	"github.com/startracex/wangpkg/pkg/execute"
	"github.com/startracex/wangpkg/pkg/fmtutil"
	"github.com/startracex/wangpkg/pkg/lockfile"
	"github.com/startracex/wangpkg/pkg/manifest"
	"github.com/startracex/wangpkg/pkg/osutil"
	"github.com/startracex/wangpkg/pkg/platform"
	"github.com/startracex/wangpkg/pkg/resolve"
	"github.com/startracex/wangpkg/pkg/specifier"
	"github.com/startracex/wangpkg/pkg/storage"
	"github.com/startracex/wangpkg/pkg/workspace"
	"golang.org/x/sync/semaphore"
)

// storeName builds the store directory name of a package version; the slash of a scoped name is replaced so it stays a single path segment.
func storeName(name, version string) string {
	return strings.ReplaceAll(name, "/", "+") + "@" + version
}

const packageJSONName = "package.json"

type InstallResult struct {
	ResolvedNode *resolve.ResolvedNode
	DistPath     string
	Links        []Link
	TopLevel     bool
	Matched      bool
}

type Link struct {
	Target string
	Source string
}

// materializeState guards the one-time file materialization of a distribution directory.
type materializeState struct {
	once sync.Once
	err  error
}

type Installer struct {
	Store          *storage.Store
	Lockfile       *lockfile.Lockfile
	PackageAliases map[*workspace.Package][]string
	Platform       platform.Platform
	Weighted       *semaphore.Weighted
	Workspace      *workspace.Workspace
	Locked         bool
	Latest         bool
	Previous       *lockfile.Lockfile
	OnInstall      func(*InstallResult)
	materialized   concurrent.Map[string, *materializeState]
	fetched        concurrent.Map[string, struct{}]
	seenInstalled  concurrent.Map[string, struct{}]
	copies         copyLanes
}

// InstallWorkspace installs the resolved nodes of every workspace package.
func (i *Installer) InstallWorkspace(n map[*workspace.Package]map[string]*resolve.ResolvedNode) (map[*workspace.Package]map[string]*InstallResult, error) {
	pkgs := i.Workspace.Packages()
	m := concurrent.NewMap[*workspace.Package, map[string]*InstallResult](len(pkgs))
	eg := concurrent.NewErrGroup()
	for _, pkg := range pkgs {
		nodes := n[pkg]
		eg.Delay(func() error {
			results, err := i.installNodes(pkg, nodes)
			if err != nil {
				return annotate(pkg.Name, err)
			}
			m.Set(pkg, results)
			return nil
		})
	}

	if err := eg.Wait(); err != nil {
		return nil, err
	}
	results := m.Map()

	if err := i.writeBins(results); err != nil {
		return nil, fmt.Errorf("write bins: %w", err)
	}

	if err := i.createLinks(results); err != nil {
		return nil, fmt.Errorf("create links: %w", err)
	}

	if err := i.pruneLinks(results); err != nil {
		return nil, fmt.Errorf("prune links: %w", err)
	}

	return results, nil
}

func (i *Installer) materialize(distPath string, fm *storage.FileMap) error {
	if fm == nil {
		return nil
	}
	st := i.materialized.Take(distPath, func(old *materializeState, hasOld bool) (*materializeState, bool) {
		if hasOld && old != nil {
			return old, false
		}
		return new(materializeState), false
	})
	st.once.Do(func() { st.err = i.copyFileMap(distPath, fm) })
	return st.err
}

// copyFileMap copies every stored chunk into the package directory;
// node_modules keeps its own copies so editing an installed file cannot corrupt the content-addressed store.
func (i *Installer) copyFileMap(distPath string, fm *storage.FileMap) error {
	if err := os.MkdirAll(distPath, 0o755); err != nil {
		return fmt.Errorf("create package dir %s: %w", distPath, err)
	}

	if i.Weighted != nil {
		if err := i.Weighted.Acquire(context.Background(), 1); err != nil {
			return fmt.Errorf("acquire disk slot: %w", err)
		}
		defer i.Weighted.Release(1)
	}

	dirs := make(map[string]struct{}, 8)
	copyOne := func(name string, file storage.File) error {
		if !filepath.IsLocal(name) {
			return fmt.Errorf("unsafe file path %q in %s", name, distPath)
		}
		dst := filepath.Join(distPath, name)
		dir := filepath.Dir(dst)
		if _, ok := dirs[dir]; !ok {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return fmt.Errorf("create dir %s: %w", dir, err)
			}
			dirs[dir] = struct{}{}
		}
		src, err := i.Store.RealPath(file.Integrity)
		if err != nil {
			return fmt.Errorf("resolve stored path of %s: %w", name, err)
		}
		if err := i.copies.do(src, func() error {
			return osutil.CopyFileIfAbsent(src, dst)
		}); err != nil {
			return fmt.Errorf("materialize %s: %w", name, err)
		}
		return nil
	}

	manifest, hasManifest := fm.Files[packageJSONName]
	for name, file := range fm.Files {
		if name == packageJSONName {
			continue
		}
		if err := copyOne(name, file); err != nil {
			return err
		}
	}
	if hasManifest {
		if err := copyOne(packageJSONName, manifest); err != nil {
			return err
		}
	}
	return nil
}

func (i *Installer) writeBins(results map[*workspace.Package]map[string]*InstallResult) error {
	eg := &concurrent.ErrGroup{Weighted: i.Weighted}
	for pkg, irs := range results {
		providers := make([]execute.BinProvider, 0, len(irs))
		for _, ir := range irs {
			if !ir.TopLevel {
				continue
			}
			bins := ir.ResolvedNode.Manifest.Bin()
			if len(bins) == 0 {
				continue
			}
			providers = append(providers, execute.BinProvider{
				Key:      ir.ResolvedNode.Specifier.String(),
				DistPath: ir.DistPath,
				Bins:     bins,
			})
		}
		eg.Delay(func() error {
			return execute.ReconcileBins(pkg.Dir, providers)
		})
	}
	return eg.Wait()
}

func (i *Installer) createLinks(results map[*workspace.Package]map[string]*InstallResult) error {
	links := make(map[string]Link)
	for _, irs := range results {
		for _, ir := range irs {
			for _, request := range ir.Links {
				if existing, ok := links[request.Target]; ok && existing.Source != request.Source {
					continue
				}
				links[request.Target] = request
			}
		}
	}

	eg := &concurrent.ErrGroup{Weighted: i.Weighted}
	for _, request := range links {
		eg.Delay(func() error {
			if err := os.MkdirAll(filepath.Dir(request.Target), 0777); err != nil {
				return fmt.Errorf("create link dir %s: %w", filepath.Dir(request.Target), err)
			}
			if err := osutil.Symlink(request.Source, request.Target); err != nil {
				return fmt.Errorf("link %s to %s: %w", request.Source, request.Target, err)
			}
			return nil
		})
	}
	return eg.Wait()
}

// pruneLinks removes stale top-level entries under each workspace package's node_modules that are not part of the current install result.
func (i *Installer) pruneLinks(results map[*workspace.Package]map[string]*InstallResult) error {
	eg := &concurrent.ErrGroup{Weighted: i.Weighted}
	for pkg, irs := range results {
		desired := topLevelAliases(pkg.Dir, irs)
		managed := i.managedAliases(pkg)
		eg.Delay(func() error {
			return pruneNodeModules(filepath.Join(pkg.Dir, constants.ModulesDirName), desired, managed)
		})
	}
	return eg.Wait()
}

// managedAliases returns the aliases wangpkg installed for pkg. Entries outside this set belong to another tool and must survive the prune.
func (i *Installer) managedAliases(pkg *workspace.Package) map[string]struct{} {
	managed := make(map[string]struct{})
	for _, lf := range []*lockfile.Lockfile{i.Previous, i.Lockfile} {
		if lf == nil {
			continue
		}
		lp, ok := lf.Workspaces.Get(pkg.Rel)
		if !ok {
			continue
		}
		for alias := range lp.Resolutions.Iterator() {
			managed[alias] = struct{}{}
		}
	}
	return managed
}

func topLevelAliases(pkgDir string, irs map[string]*InstallResult) map[string]struct{} {
	nmDir := filepath.Join(pkgDir, constants.ModulesDirName)
	desired := make(map[string]struct{})
	for _, ir := range irs {
		if !ir.TopLevel {
			continue
		}
		for _, link := range ir.Links {
			rel, err := filepath.Rel(nmDir, link.Target)
			if err != nil {
				continue
			}
			rel = filepath.ToSlash(rel)
			if !isTopLevelAlias(rel) {
				continue
			}
			desired[rel] = struct{}{}
		}
	}
	return desired
}

func isTopLevelAlias(rel string) bool {
	if rel == "" || rel == "." || strings.HasPrefix(rel, "../") || strings.Contains(rel, "/../") {
		return false
	}
	if strings.HasPrefix(rel, "@") {
		scope, name, ok := strings.Cut(rel, "/")
		return ok && scope != "@" && name != "" && !strings.Contains(name, "/")
	}
	return !strings.Contains(rel, "/")
}

// pruneNodeModules removes stale entries below nmDir that wangpkg installed but the current result no longer needs.
func pruneNodeModules(nmDir string, desired, managed map[string]struct{}) error {
	entries, err := os.ReadDir(nmDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		path := filepath.Join(nmDir, name)
		if strings.HasPrefix(name, "@") {
			if !e.IsDir() {
				continue
			}
			scoped, err := os.ReadDir(path)
			if err != nil {
				return err
			}
			for _, se := range scoped {
				alias := name + "/" + se.Name()
				if _, ok := desired[alias]; ok {
					continue
				}
				if _, ok := managed[alias]; !ok {
					continue
				}
				if err := removeModuleEntry(filepath.Join(path, se.Name())); err != nil {
					return fmt.Errorf("remove stale %s: %w", alias, err)
				}
			}
			if err := osutil.RemoveDirIfEmpty(path); err != nil {
				return err
			}
			continue
		}
		if _, ok := desired[name]; ok {
			continue
		}
		if _, ok := managed[name]; !ok {
			continue
		}
		if err := removeModuleEntry(path); err != nil {
			return fmt.Errorf("remove stale %s: %w", name, err)
		}
	}
	return nil
}

func removeModuleEntry(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	isLink := info.Mode()&os.ModeSymlink != 0 || info.Mode()&fs.ModeIrregular != 0
	if info.IsDir() && !isLink {
		return os.RemoveAll(path)
	}
	return os.Remove(path)
}

func (i *Installer) installNodes(pkg *workspace.Package, nodes map[string]*resolve.ResolvedNode) (map[string]*InstallResult, error) {

	// Track which packages have already been installed to avoid duplicate work.
	installed := concurrent.NewMap[string, *InstallResult](len(nodes))
	for alias, node := range nodes {
		ir, err := i.installResolvedNode(node, pkg, installed)
		if err != nil {
			return nil, annotate(alias, err)
		}

		if ir.Matched {
			ir.TopLevel = true
			newname := filepath.Join(pkg.Dir, constants.ModulesDirName, alias)
			ir.Links = append(ir.Links, Link{Target: newname, Source: ir.DistPath})
		}
	}

	// Save resolved tree
	if !i.Locked {
		resolve.SaveResolvedNodes(i.Lockfile, nodes, pkg, i.PackageAliases[pkg])
	}

	return installed.Map(), nil
}

func (i *Installer) installResolvedNode(node *resolve.ResolvedNode, pkg *workspace.Package, installed *concurrent.Map[string, *InstallResult]) (*InstallResult, error) {
	key := node.Specifier.String()

	if ir, ok := installed.Get(key); ok {
		return ir, nil
	}

	mp := matchPlatform(node.Manifest, i.Platform)
	distPath, link, err := i.prepareArtifact(node, pkg, mp)
	if err != nil {
		return nil, annotateSpec(node.Specifier, err)
	}

	ir := &InstallResult{
		ResolvedNode: node,
		DistPath:     distPath,
		Matched:      mp,
	}
	installed.Set(key, ir)
	if link != nil {
		ir.Links = append(ir.Links, *link)
	}

	// Install and link peer dependencies into this package's node_modules
	for peerName, peerNode := range node.Dependencies {
		if peerNode.Resolution.Mode&deps.ModePeer != 0 {
			peerIR, err := i.installResolvedNode(peerNode, pkg, installed)
			if err != nil {
				if peerNode.Resolution.Mode&deps.ModeOptional != 0 {
					continue
				}
				return nil, err
			}

			linkPath := filepath.Join(distPath, constants.ModulesDirName, peerName)
			ir.Links = append(ir.Links, Link{Target: linkPath, Source: peerIR.DistPath})
		}
	}

	// Install and link satisfied peers (peers provided by context, not in Dependencies)
	for peerName, peerResolution := range node.SatisfiedPeers {
		if _, exists := node.Dependencies[peerName]; exists {
			continue
		}
		peerSpec, err := specifier.Parse(peerResolution.Resolved)
		if err != nil {
			continue
		}
		regSpec, isReg := peerSpec.(*specifier.RegistrySpecifier)
		if !isReg {
			continue
		}

		peerPath := i.contentDir(peerName, regSpec.Version)
		linkPath := filepath.Join(distPath, constants.ModulesDirName, peerName)
		ir.Links = append(ir.Links, Link{Target: linkPath, Source: peerPath})
	}

	// Install regular dependencies.
	depLinks := concurrent.NewMap[string, *InstallResult](len(node.Dependencies))
	eg := concurrent.NewErrGroup()
	for alias, depNode := range node.Dependencies {
		if depNode.Resolution.Mode&deps.ModePeer != 0 {
			continue // already handled above
		}
		eg.Delay(func() error {
			depIR, err := i.installResolvedNode(depNode, pkg, installed)
			if err != nil {
				return err
			}
			if mp && depIR.Matched {
				depLinks.Set(alias, depIR)
			}
			return nil
		})
	}
	if err := eg.Wait(); err != nil {
		return nil, err
	}

	for alias, result := range depLinks.Iterator() {
		newname := filepath.Join(distPath, constants.ModulesDirName, alias)
		ir.Links = append(ir.Links, Link{Target: newname, Source: result.DistPath})
	}

	if i.OnInstall != nil && i.markInstalled(key) {
		i.OnInstall(ir)
	}
	return ir, nil
}

func (i *Installer) markInstalled(key string) bool {
	var isNew bool
	i.seenInstalled.Take(key, func(old struct{}, hasOld bool) (struct{}, bool) {
		isNew = !hasOld
		return old, false
	})
	return isNew
}

func (i *Installer) prepareArtifact(node *resolve.ResolvedNode, pkg *workspace.Package, shouldStore bool) (string, *Link, error) {
	switch spec := node.Specifier.(type) {
	case *specifier.RegistrySpecifier:
		distPath, ok := i.fetchDistPath(node)
		if !ok {
			return "", nil, fmt.Errorf("registry package %s has no install path", spec)
		}
		if !shouldStore {
			return distPath, nil, nil
		}
		if _, err := os.Stat(filepath.Join(distPath, packageJSONName)); err == nil {
			// The manifest is materialized last, so its presence means the package is complete.
			return distPath, nil, nil
		}
		if err := i.materializeFetched(node, distPath); err != nil {
			return "", nil, fmt.Errorf("fetch artifact of %s: %w", spec, err)
		}
		return distPath, nil, nil

	case *specifier.LinkSpecifier:
		pkgDir := filepath.Join(pkg.Dir, spec.Path)
		distPath := filepath.Join(pkg.Dir, constants.ModulesDirName, spec.Alias())
		if !shouldStore {
			return distPath, nil, nil
		}
		return distPath, &Link{Target: distPath, Source: pkgDir}, nil

	case *specifier.FileSpecifier:
		srcPath := spec.Path
		if !filepath.IsAbs(srcPath) {
			srcPath = filepath.Join(pkg.Dir, srcPath)
		}
		info, err := os.Stat(srcPath)
		if err != nil {
			return "", nil, fmt.Errorf("stat file dependency %s: %w", spec.Path, err)
		}
		if info.IsDir() {
			distPath := filepath.Join(pkg.Dir, constants.ModulesDirName, spec.Alias())
			if !shouldStore {
				return distPath, nil, nil
			}
			return distPath, &Link{Target: distPath, Source: srcPath}, nil
		}
		pkgName := node.Manifest.Name
		if pkgName == "" {
			pkgName = spec.Alias()
		}
		pkgVersion := node.Manifest.Version
		if pkgVersion == "" {
			pkgVersion = "0.0.0"
		}
		distPath := i.contentDir(pkgName, pkgVersion)
		if !shouldStore {
			return distPath, nil, nil
		}
		tarballURL := node.Manifest.Dist.Tarball
		if tarballURL == "" {
			tarballURL = "file://" + filepath.ToSlash(srcPath)
		}
		if err := i.importLocalArtifact(node, distPath, srcPath, tarballURL); err != nil {
			return "", nil, fmt.Errorf("import file tarball %s: %w", spec.Path, err)
		}
		return distPath, nil, nil

	case *specifier.URLSpecifier:
		distPath, ok := i.fetchDistPath(node)
		if !ok {
			return "", nil, fmt.Errorf("url package %s has no install path", spec)
		}
		if !shouldStore {
			return distPath, nil, nil
		}
		if err := i.materializeFetched(node, distPath); err != nil {
			return "", nil, fmt.Errorf("fetch url artifact %s: %w", spec.URL, err)
		}
		return distPath, nil, nil

	case *specifier.GitSpecifier:
		if spec.Commit == "" {
			return "", nil, fmt.Errorf("git dependency %s is not pinned to a commit", spec)
		}
		src := i.Store.GitDir(spec.Commit)
		if spec.Subpath != "" {
			src = filepath.Join(src, filepath.FromSlash(spec.Subpath))
		}
		if !shouldStore {
			return src, nil, nil
		}
		if _, err := os.Stat(filepath.Join(src, "package.json")); err != nil {
			return "", nil, fmt.Errorf("git checkout %s missing: %w", spec.Commit, err)
		}
		return src, nil, nil

	case *specifier.WorkspaceSpecifier:
		targetPackage, ok := i.Workspace.NameOf(spec.Name)
		if !ok {
			return "", nil, fmt.Errorf("workspace %s not found", spec.Name)
		}
		return targetPackage.Dir, nil, nil

	default:
		return "", nil, fmt.Errorf("unsupported specifier type for installation: %T", node.Specifier)
	}
}

// fetchDistPath returns the virtual-store directory of a registry or URL package.
func (i *Installer) fetchDistPath(node *resolve.ResolvedNode) (string, bool) {
	name, version, ok := remoteIdentity(node)
	if !ok {
		return "", false
	}
	return i.contentDir(name, version), true
}

func remoteIdentity(node *resolve.ResolvedNode) (name, version string, ok bool) {
	switch spec := node.Specifier.(type) {
	case *specifier.RegistrySpecifier:
		name = node.Manifest.Name
		version = node.Manifest.Version
		if name == "" {
			name = spec.Name
		}
		if version == "" {
			version = spec.Version
		}
		return name, version, true
	case *specifier.URLSpecifier:
		name = node.Manifest.Name
		if name == "" {
			name = spec.Alias()
		}
		version = node.Manifest.Version
		if version == "" {
			version = "0.0.0"
		}
		return name, version, true
	default:
		return "", "", false
	}
}

// contentDir is the materialized directory of one package version inside the virtual store.
func (i *Installer) contentDir(name, version string) string {
	return filepath.Join(
		i.Workspace.Root().Dir,
		constants.ModulesDirName,
		constants.ModulesStoreDirName,
		storeName(name, version),
		constants.ModulesDirName,
		name,
	)
}

func (i *Installer) fetchArtifact(d manifest.Dist) (*storage.FileMap, error) {
	if i.Weighted != nil {
		if err := i.Weighted.Acquire(context.Background(), 1); err != nil {
			return nil, fmt.Errorf("acquire install slot: %w", err)
		}
		defer i.Weighted.Release(1)
	}
	return i.Store.FetchArtifact(d)
}

func (i *Installer) materializeFetched(node *resolve.ResolvedNode, distPath string) error {
	fm, err := i.fetchArtifact(node.Manifest.Dist)
	if err != nil {
		return err
	}
	if err := i.materialize(distPath, fm); err != nil {
		return err
	}
	i.Store.ForgetArtifact(node.Manifest.Dist)
	return nil
}

func (i *Installer) importLocalArtifact(node *resolve.ResolvedNode, distPath, srcPath, tarballURL string) error {
	file, err := os.Open(srcPath)
	if err != nil {
		return fmt.Errorf("open tarball %s: %w", srcPath, err)
	}
	defer func() { _ = file.Close() }()

	var fm *storage.FileMap
	indexed := node.Manifest.Dist.Integrity != ""
	if indexed {
		fm, err = i.Store.ImportArtifact(node.Manifest.Dist, file)
	} else {
		fm, _, err = i.Store.IngestTarball(tarballURL, file)
	}
	if err != nil {
		return err
	}
	if err := i.materialize(distPath, fm); err != nil {
		return err
	}
	if indexed {
		i.Store.ForgetArtifact(node.Manifest.Dist)
	}
	return nil
}

func (i *Installer) Save() error {
	if i.Locked {
		return nil
	}
	for pkg := range i.PackageAliases {
		filePath := pkg.Manifest.FilePath
		content, err := fmtutil.FormatJSON(filePath, pkg.Manifest)
		if err != nil {
			return fmt.Errorf("format manifest %s: %w", filePath, err)
		}

		if err := osutil.WriteFileIfNotEqual(filePath, content, 0o644); err != nil {
			return fmt.Errorf("write manifest %s: %w", filePath, err)
		}
	}
	if err := lockfile.WriteLockfile(filepath.Join(i.Workspace.Root().Dir, lockfile.LockfileName), i.Lockfile); err != nil {
		return fmt.Errorf("write lockfile: %w", err)
	}
	return nil
}
