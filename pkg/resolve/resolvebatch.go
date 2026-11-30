package resolve

import (
	"context"
	"fmt"

	"github.com/Masterminds/semver/v3"
	"github.com/startracex/wangpkg/pkg/concurrent"
	"github.com/startracex/wangpkg/pkg/deps"
	"github.com/startracex/wangpkg/pkg/lockfile"
	"github.com/startracex/wangpkg/pkg/manifest"
	"github.com/startracex/wangpkg/pkg/specifier"
)

type ResolvedNode struct {
	Specifier      specifier.Specifier
	Manifest       *manifest.Manifest
	Resolution     lockfile.Resolution
	Dependencies   map[string]*ResolvedNode
	SatisfiedPeers map[string]lockfile.Resolution
}

type batchOptions struct {
	Dependencies    map[string]manifest.DependencyMeta
	PeerContext     PeerContext
	LockfilePackage *lockfile.Package
}

type batchTarget struct {
	Specifier       specifier.Specifier
	DependencyMeta  manifest.DependencyMeta
	LockfilePackage *lockfile.Package
}

func (n *ResolvedNode) Walk(fn func(*ResolvedNode)) {
	if n == nil || fn == nil {
		return
	}
	fn(n)
	for _, dep := range n.Dependencies {
		dep.Walk(fn)
	}
}

// resolveBatch resolves a batch of dependencies into complete dependency trees.
func (r *Resolver) resolveBatch(opts batchOptions) (map[string]*ResolvedNode, error) {
	if len(opts.Dependencies) == 0 {
		return make(map[string]*ResolvedNode), nil
	}

	peerContext := opts.PeerContext
	if peerContext == nil {
		peerContext = NewPeerContext()
	}

	targets := make(map[string]*batchTarget, len(opts.Dependencies))

	for alias, meta := range opts.Dependencies {
		var (
			depSpec    specifier.Specifier
			depLockPkg *lockfile.Package
			err        error
		)

		lockedVersion := ""
		if !r.skipLockfile(alias) && opts.LockfilePackage != nil {
			resolution, ok := opts.LockfilePackage.Resolutions.Get(alias)
			if ok && lockedResolutionAccepted(meta.Version, resolution.Resolved) {
				lockedVersion = resolution.Resolved
			}
		}

		switch {
		case r.skipLockfile(alias):
			version := meta.Version
			if r.Latest {
				version = "*"
			}
			depSpec, err = specifier.Parse(specifier.JoinAlias(alias, version))
		case lockedVersion != "":
			depSpec, err = specifier.Parse(specifier.JoinAlias(alias, lockedVersion))
		default:
			depSpec, err = specifier.Parse(specifier.JoinAlias(alias, meta.Version))
		}
		if err != nil {
			return nil, fmt.Errorf("parse specifier of %s: %w", alias, err)
		}

		if lockedVersion != "" {
			depLockPkg, _ = r.Lockfile.LookupResolvedPackage(opts.LockfilePackage, alias)
		}

		prr, err := r.resolveWithPeers(ResolveOptions{
			Specifier:       depSpec,
			DependencyMeta:  meta,
			LockfilePackage: depLockPkg,
			PeerContext:     peerContext,
		})
		if err != nil {
			return nil, err
		}

		targets[alias] = &batchTarget{
			Specifier:       prr.Specifier,
			DependencyMeta:  meta,
			LockfilePackage: depLockPkg,
		}
	}

	// Let siblings see each other as peer providers.
	unifiedPeerContext := peerContext.Clone()
	for alias, t := range targets {
		unifiedPeerContext[alias] = t.Specifier
	}

	trees := make(map[string]*ResolvedNode, len(targets))
	for alias, t := range targets {
		node, err := r.resolveNode(ResolveOptions{
			Specifier:       t.Specifier,
			DependencyMeta:  t.DependencyMeta,
			LockfilePackage: t.LockfilePackage,
			PeerContext:     unifiedPeerContext,
		})
		if err != nil {
			return nil, err
		}
		trees[alias] = node
	}

	return trees, nil
}

// resolveNode builds a ResolvedNode, including peers and regular dependencies.
func (r *Resolver) resolveNode(opts ResolveOptions) (*ResolvedNode, error) {
	ctx := opts.CallCtx
	if ctx == nil {
		ctx = r.ResolveContext
	}
	if ctx == nil {
		ctx = concurrent.WithCallGroupToken(context.Background())
	}

	key := opts.Specifier.String()
	truncated := false
	node, err := r.resolveNodes.DoContext(ctx, key, func() (*ResolvedNode, error) {
		current := opts.History.push(opts.Specifier)

		prr, err := r.resolveWithPeers(opts)
		if err != nil {
			return nil, err
		}

		node := &ResolvedNode{
			Specifier:      prr.Specifier,
			Manifest:       prr.Manifest,
			Resolution:     prr.Resolution,
			Dependencies:   make(map[string]*ResolvedNode),
			SatisfiedPeers: prr.SatisfiedPeerResolutions,
		}

		childPeerContext := prr.UpdatedPeerContext.Clone()
		childPeerContext[opts.Specifier.Alias()] = prr.Specifier

		if !r.NoPeer {
			for peerName, peerInstall := range prr.PeerInstallResults {
				if current.contains(peerName) {
					continue
				}

				peerMode := deps.ModePeer
				if peerInstall.IsOptional {
					peerMode |= deps.ModeOptional
				}
				peerNode, err := r.resolveNode(
					ResolveOptions{
						Specifier: peerInstall.Specifier,
						DependencyMeta: manifest.DependencyMeta{
							Version: peerInstall.Specifier.String(),
							Mode:    peerMode,
						},
						LockfilePackage: peerInstall.LockfilePackage,
						History:         current,
						PeerContext:     childPeerContext,
						CallCtx:         concurrent.WithCallGroupToken(context.Background()),
					},
				)
				if err != nil {
					if peerInstall.IsOptional {
						continue
					}
					return nil, err
				}

				node.Dependencies[peerName] = peerNode
				childPeerContext[peerName] = peerInstall.Specifier
			}
		}

		for alias, depResult := range prr.Dependencies.Iterator() {
			if current.contains(alias) {
				truncated = true
				continue
			}
			depNode, err := r.resolveNode(
				ResolveOptions{
					Specifier: depResult.Specifier,
					DependencyMeta: manifest.DependencyMeta{
						Mode: depResult.Resolution.Mode,
					},
					LockfilePackage: r.findLockfilePackage(depResult.Specifier),
					PeerContext:     childPeerContext,
					History:         current,
				},
			)
			if err != nil {
				return nil, err
			}
			node.Dependencies[alias] = depNode
		}

		return node, nil
	})
	if err != nil {
		return nil, err
	}
	if truncated {
		r.resolveNodes.Forget(key)
	}
	return node, nil
}

func (r *Resolver) findLockfilePackage(spec specifier.Specifier) *lockfile.Package {
	if r.Lockfile == nil {
		return nil
	}
	pkg, _ := r.Lockfile.Packages.Get(spec.String())
	return pkg
}

func lockedResolutionAccepted(request, resolved string) bool {
	if !isVersionOrConstraint(request) {
		return true
	}
	resolvedSpec, err := specifier.Parse(resolved)
	if err != nil {
		return false
	}
	regSpec, ok := resolvedSpec.(*specifier.RegistrySpecifier)
	if !ok {
		return false
	}
	return checkVersionSatisfies(regSpec.Version, request)
}

func isVersionOrConstraint(request string) bool {
	if request == "" || request == "*" {
		return true
	}
	if _, err := semver.NewVersion(request); err == nil {
		return true
	}
	_, err := semver.NewConstraint(request)
	return err == nil
}
