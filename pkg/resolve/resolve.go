package resolve

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"sync"

	"github.com/startracex/wangpkg/pkg/concurrent"
	"github.com/startracex/wangpkg/pkg/deps"
	"github.com/startracex/wangpkg/pkg/lockfile"
	"github.com/startracex/wangpkg/pkg/manifest"
	"github.com/startracex/wangpkg/pkg/npmini"
	"github.com/startracex/wangpkg/pkg/specifier"
	"github.com/startracex/wangpkg/pkg/storage"
	"github.com/startracex/wangpkg/pkg/workspace"
	"golang.org/x/sync/semaphore"
)

type ResolveResult struct {
	Specifier      specifier.Specifier
	Manifest       *manifest.Manifest
	PeerContext    PeerContext
	Resolution     lockfile.Resolution
	Dependencies   *concurrent.Map[string, *ResolveResult]
	PeerRequests   *concurrent.Map[string, PeerRequests]
	SatisfiedPeers *concurrent.Map[string, lockfile.Resolution]

	expandOnce sync.Once
	expandErr  error
}

// newResolveResult returns an expandable result whose maps are shared by every caller that resolves the same specifier, instead of cloning them per call.
func newResolveResult(spec specifier.Specifier, m *manifest.Manifest, peerContext PeerContext) *ResolveResult {
	return &ResolveResult{
		Specifier:      spec,
		Manifest:       m,
		PeerContext:    peerContext,
		Dependencies:   new(concurrent.Map[string, *ResolveResult]),
		PeerRequests:   new(concurrent.Map[string, PeerRequests]),
		SatisfiedPeers: new(concurrent.Map[string, lockfile.Resolution]),
	}
}

// history is an immutable chain of specifiers from the workspace root; branches share the parent chain instead of cloning a slice per edge.
type history struct {
	spec   specifier.Specifier
	parent *history
}

// contains reports whether an alias already appears in the chain.
func (h *history) contains(alias string) bool {
	for node := h; node != nil; node = node.parent {
		if node.spec.Alias() == alias {
			return true
		}
	}
	return false
}

// push returns a new chain ending with spec.
func (h *history) push(spec specifier.Specifier) *history {
	return &history{spec: spec, parent: h}
}

type ResolveOptions struct {
	LockfilePackage *lockfile.Package
	DependencyMeta  manifest.DependencyMeta
	PeerContext     PeerContext
	Specifier       specifier.Specifier
	History         *history
	CallCtx         context.Context
}

type Resolver struct {
	OnResolve      func(*ResolveResult)
	seenResolved   concurrent.Map[string, struct{}]
	resolveResults concurrent.CallGroup[*ResolveResult]
	resolveNodes   concurrent.CallGroup[*ResolvedNode]
	ResolveContext context.Context
	DocumentsCache *manifest.DocumentCache
	NpmINI         *npmini.NpmINI
	Transport      http.RoundTripper
	Store          *storage.Store
	Weighted       *semaphore.Weighted
	Workspace      *workspace.Workspace
	Lockfile       *lockfile.Lockfile
	Locked         bool
	PreferLockfile bool
	NoPeer         bool
	Offline        bool
	Update         bool
	Latest         bool
	UpdateAliases  map[string]struct{}
}

func (o ResolveOptions) ResolveKey() string {
	return o.Specifier.String()
}

// preferLockfileMeta reports whether resolve should use lockfile entries instead of store manifests.
func (r *Resolver) preferLockfileMeta() bool {
	if r.Locked {
		return true
	}
	return r.PreferLockfile && !r.Update
}

func (r *Resolver) skipLockfile(alias string) bool {
	if !r.Update {
		return false
	}
	if len(r.UpdateAliases) == 0 {
		return true
	}
	_, ok := r.UpdateAliases[alias]
	return ok
}

func (r *Resolver) updateSpecifier(spec specifier.Specifier) specifier.Specifier {
	if !r.Latest {
		return spec
	}
	rs, ok := spec.(*specifier.RegistrySpecifier)
	if !ok {
		return spec
	}
	return rs.WithVersion("*")
}

// ResolveWorkspace resolves the dependencies of every workspace package.
func (r *Resolver) ResolveWorkspace() (map[*workspace.Package]map[string]*ResolvedNode, error) {
	if r.ResolveContext == nil {
		r.ResolveContext = concurrent.WithCallGroupToken(context.Background())
	}
	m := concurrent.NewMap[*workspace.Package, map[string]*ResolvedNode](len(r.Workspace.Packages()))
	for _, pkg := range r.Workspace.Packages() {
		nodes, err := r.ResolvePackage(pkg)
		if err != nil {
			return nil, annotate(pkg.Name, err)
		}
		m.Set(pkg, nodes)
	}
	return m.Map(), nil
}

func (r *Resolver) ResolvePackage(pkg *workspace.Package) (map[string]*ResolvedNode, error) {
	lockfilePkg, _ := r.Lockfile.Workspaces.Get(pkg.Rel)

	mode := deps.ModeDev | deps.ModeOptional | deps.ModeProd
	if !r.NoPeer {
		mode |= deps.ModePeer
	}
	depMeta := pkg.DependenciesMeta(mode)
	return r.resolveBatch(batchOptions{
		Dependencies:    depMeta,
		LockfilePackage: lockfilePkg,
	})
}

func (r *Resolver) Resolve(opts ResolveOptions) (*ResolveResult, error) {
	key := opts.ResolveKey()
	ctx := opts.CallCtx
	if ctx == nil {
		ctx = r.ResolveContext
	}
	if ctx == nil {
		ctx = concurrent.WithCallGroupToken(context.Background())
		if r.ResolveContext == nil {
			r.ResolveContext = ctx
		}
	}
	// Resolve the manifest first so CallGroup can share it before expandDeps runs.
	result, err := r.resolveResults.DoContext(ctx, key, func() (*ResolveResult, error) {
		return r.resolveManifest(opts)
	})
	if err != nil {
		return nil, annotateSpec(opts.Specifier, err)
	}
	if err := result.ensureExpanded(r, opts); err != nil {
		return nil, annotateSpec(opts.Specifier, err)
	}
	if r.OnResolve != nil && r.markResolved(result.Specifier.String()) {
		r.OnResolve(result)
	}
	return &ResolveResult{
		Specifier:   result.Specifier,
		Manifest:    result.Manifest,
		PeerContext: result.PeerContext,
		Resolution: lockfile.Resolution{
			Resolved: result.Specifier.String(),
			Mode:     opts.DependencyMeta.Mode,
		},
		Dependencies:   result.Dependencies,
		PeerRequests:   result.PeerRequests,
		SatisfiedPeers: result.SatisfiedPeers,
	}, nil
}

func (r *Resolver) resolveManifest(opts ResolveOptions) (*ResolveResult, error) {
	var (
		resolvedManifest  *manifest.Manifest
		resolvedSpecifier specifier.Specifier
		peerContext       PeerContext
		err               error
	)
	if opts.PeerContext == nil {
		peerContext = NewPeerContext()
	} else {
		peerContext = opts.PeerContext
	}

	switch requestSpecifier := opts.Specifier.(type) {
	case *specifier.RegistrySpecifier:
		if r.Lockfile != nil && opts.LockfilePackage != nil && !r.skipLockfile(requestSpecifier.Alias()) {
			resolvedManifest, err = r.resolveFromLockfilePackage(opts.LockfilePackage)
			if err == nil {
				version := resolvedManifest.Version
				if version == "" {
					version = requestSpecifier.Version
				}
				resolvedSpecifier = requestSpecifier.WithVersion(version)
				return newResolveResult(resolvedSpecifier, resolvedManifest, peerContext), nil
			}
		}

		if r.Locked {
			return nil, fmt.Errorf("%s not found in lockfile", opts.Specifier)
		}

		resolvedManifest, _, err = r.ResolveRegistrySpecifier(requestSpecifier)
		if err != nil {
			return nil, err
		}
		resolvedSpecifier = requestSpecifier.WithVersion(resolvedManifest.Version)

	case *specifier.LinkSpecifier:
		resolvedManifest, err = r.resolveFromDir(filepath.Join(r.Workspace.Root().Dir, requestSpecifier.Path))
		if err != nil {
			return nil, err
		}
		resolvedSpecifier = requestSpecifier

	case *specifier.FileSpecifier:
		resolvedManifest, resolvedSpecifier, err = r.ResolveFileSpecifier(requestSpecifier)
		if err != nil {
			return nil, err
		}

	case *specifier.URLSpecifier:
		resolvedManifest, resolvedSpecifier, err = r.ResolveURLSpecifier(requestSpecifier)
		if err != nil {
			return nil, err
		}

	case *specifier.GitSpecifier:
		resolvedManifest, resolvedSpecifier, err = r.ResolveGitSpecifier(requestSpecifier)
		if err != nil {
			return nil, err
		}

	case *specifier.WorkspaceSpecifier:
		targetPackage, ok := r.Workspace.NameOf(requestSpecifier.Name)
		if !ok {
			return nil, fmt.Errorf("workspace %s not found", requestSpecifier.Name)
		}
		resolvedManifest = targetPackage.Manifest
		version := requestSpecifier.Version
		switch version {
		case "":
			version = "*"
		case "*", "^", "~":
		default:
			if version != targetPackage.Version && !checkVersionSatisfies(targetPackage.Version, version) {
				return nil, fmt.Errorf("workspace %s@%s does not satisfy %s", targetPackage.Name, targetPackage.Version, version)
			}
		}
		resolvedSpecifier = requestSpecifier.WithVersion(version)

	default:
		return nil, fmt.Errorf("unsupported specifier type: %T", opts.Specifier)
	}

	return newResolveResult(resolvedSpecifier, resolvedManifest, peerContext), nil
}

func (result *ResolveResult) ensureExpanded(r *Resolver, opts ResolveOptions) error {
	dropped := false
	result.expandOnce.Do(func() {
		var childLockfilePackage *lockfile.Package
		if r.Lockfile != nil {
			switch spec := result.Specifier.(type) {
			case *specifier.RegistrySpecifier:
				childLockfilePackage, _ = r.Lockfile.Packages.Get(spec.String())
			case *specifier.WorkspaceSpecifier:
				if targetPackage, ok := r.Workspace.NameOf(spec.Name); ok {
					childLockfilePackage, _ = r.Lockfile.Workspaces.Get(targetPackage.Rel)
				}
			default:
				childLockfilePackage, _ = r.Lockfile.Packages.Get(spec.String())
			}
		}
		dropped, result.expandErr = r.expandDeps(ResolveOptions{
			Specifier:       result.Specifier,
			DependencyMeta:  opts.DependencyMeta,
			LockfilePackage: childLockfilePackage,
			History:         opts.History,
			PeerContext:     opts.PeerContext,
		}, result)
	})
	if dropped {
		r.resolveResults.Forget(opts.ResolveKey())
	}
	return result.expandErr
}

func (r *Resolver) expandDeps(opts ResolveOptions, result *ResolveResult) (dropped bool, err error) {
	peerContext := opts.PeerContext.Clone()
	peerContext[opts.Specifier.Alias()] = result.Specifier

	history := opts.History.push(opts.Specifier)

	var depsOpts []ResolveOptions

	if opts.LockfilePackage != nil && r.preferLockfileMeta() {
		for alias, resolution := range opts.LockfilePackage.Resolutions.Iterator() {
			if history.contains(alias) {
				dropped = true
				continue
			}

			meta := manifest.DependencyMeta{
				Version: resolution.Resolved,
				Mode:    resolution.Mode,
			}
			if resolution.Mode&deps.ModePeer != 0 {
				if !r.NoPeer {
					result.AddPeerRequest(alias, result.Specifier.String(), meta)
				}
				continue
			}
			depSpec, err := specifier.Parse(specifier.JoinAlias(alias, resolution.Resolved))
			if err != nil {
				return false, fmt.Errorf("parse specifier of %s: %w", alias, err)
			}
			depsOpts = append(depsOpts, r.newDepOptions(depSpec, meta, opts, history, peerContext))
		}
	} else {
		depsMode := deps.ModeOptional | deps.ModeProd
		switch opts.Specifier.Type() {
		case specifier.TypeLink, specifier.TypeWorkspace:
			depsMode |= deps.ModeDev
		}

		depsMeta := result.Manifest.DependenciesMeta(depsMode)
		for alias, meta := range depsMeta {
			if history.contains(alias) {
				dropped = true
				continue
			}

			depSpec, err := specifier.Parse(specifier.JoinAlias(alias, meta.Version))
			if err != nil {
				return false, fmt.Errorf("parse specifier of %s: %w", alias, err)
			}
			depsOpts = append(depsOpts, r.newDepOptions(depSpec, meta, opts, history, peerContext))
		}

		from := result.Specifier.String()
		if !r.NoPeer {
			peerDepsMeta := result.Manifest.DependenciesMeta(deps.ModePeer)
			for peerName, meta := range peerDepsMeta {
				if history.contains(peerName) {
					continue
				}

				if _, isDirectDep := depsMeta[peerName]; isDirectDep {
					continue
				}

				if spec, ok := peerContext[peerName]; ok && checkSpecifierSatisfies(spec, meta.Version) {
					result.SatisfiedPeers.Set(peerName, lockfile.Resolution{
						Resolved: spec.String(),
						Mode:     meta.Mode,
					})
					continue
				}
				result.AddPeerRequest(peerName, from, meta)
			}
		}
	}

	// Drop peer requests that would cycle back through history.
	var cyclingPeers []string
	for peerName := range result.PeerRequests.Iterator() {
		if history.contains(peerName) {
			cyclingPeers = append(cyclingPeers, peerName)
		}
	}
	for _, peerName := range cyclingPeers {
		result.PeerRequests.Delete(peerName)
	}

	for _, depOpts := range depsOpts {
		depResult, err := r.Resolve(depOpts)
		if err != nil {
			return false, err
		}
		result.Dependencies.Set(depOpts.Specifier.Alias(), depResult)
	}
	return dropped, nil
}

func (r *Resolver) newDepOptions(depSpec specifier.Specifier, meta manifest.DependencyMeta, opts ResolveOptions, history *history, peerContext PeerContext) ResolveOptions {
	var depLockfilePackage *lockfile.Package
	if r.skipLockfile(depSpec.Alias()) {
		depSpec = r.updateSpecifier(depSpec)
	} else if r.Lockfile != nil {
		depLockfilePackage, _ = r.Lockfile.LookupResolvedPackage(opts.LockfilePackage, depSpec.Alias())
	}
	// The peer context is only mutated through clones, so every branch can share it.
	return ResolveOptions{
		Specifier:       depSpec,
		LockfilePackage: depLockfilePackage,
		History:         history,
		PeerContext:     peerContext,
		DependencyMeta:  meta,
	}
}

func (r *Resolver) markResolved(key string) bool {
	var isNew bool
	r.seenResolved.Take(key, func(old struct{}, hasOld bool) (struct{}, bool) {
		isNew = !hasOld
		return old, false
	})
	return isNew
}

func (r *ResolveResult) AddPeerRequest(peerName, from string, meta manifest.DependencyMeta) {
	r.PeerRequests.Take(peerName, func(old PeerRequests, hasOld bool) (PeerRequests, bool) {
		if !hasOld {
			old = make(PeerRequests)
		}
		old[from] = meta
		return old, false
	})
}
