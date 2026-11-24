package versioning

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Masterminds/semver/v3"
	"github.com/startracex/wangpkg/pkg/deps"
	"github.com/startracex/wangpkg/pkg/specifier"
	"github.com/startracex/wangpkg/pkg/workspace"
)

// Change is the planned update of a single package.
type Change struct {
	Pkg          *workspace.Package
	From         *semver.Version
	To           *semver.Version
	RangeUpdates map[string]string // dependency alias -> rewritten value
	Requested    bool
}

// VersionChanged reports whether the package version itself changes.
func (c *Change) VersionChanged() bool {
	return c.From != nil && c.To != nil && !c.From.Equal(c.To)
}

func (c *Change) SetManifestVersion() error {
	m := c.Pkg.Manifest
	if err := m.EnsureObject(); err != nil {
		return err
	}
	v := c.To.String()
	m.Version = v
	m.Object.Set("version", v)
	return nil
}

func (c *Change) SetDependencyVersion(alias string, value string) {
	mode := c.Pkg.Manifest.DependencyMode(alias)
	if mode == 0 {
		mode = deps.ModeProd
	}
	c.Pkg.Manifest.SetDependency(alias, value, mode)
}

// Plan is the outcome of a version bump computation.
type Plan struct {
	Changes  []*Change
	Warnings []string
}

// IsEmpty reports whether the plan has nothing to write.
func (p *Plan) IsEmpty() bool {
	for _, c := range p.Changes {
		if c.VersionChanged() || len(c.RangeUpdates) > 0 {
			return false
		}
	}
	return true
}

// Options controls how a plan is computed.
type Options struct {
	Explicit   *semver.Version
	Bump       Bump
	Dependents Bump
	Preid      string
}

// depDecl is a dependency declaration: the alias a package is required under, the mode it is declared in, and the declared value.
type depDecl struct {
	alias string
	mode  deps.Mode
	value string
}

// dependent is a package that requires another one, together with the declaration that points at it.
type dependent struct {
	pkg  *workspace.Package
	decl depDecl
}

const allModes = deps.ModeDev | deps.ModeOptional | deps.ModePeer | deps.ModeProd

// BuildPlan bumps the selected packages and propagates the change to the workspace packages that depend on them.
func BuildPlan(ws *workspace.Workspace, selected []*workspace.Package, opts Options) (*Plan, error) {
	if len(selected) == 0 {
		return nil, fmt.Errorf("no package selected")
	}
	if opts.Explicit == nil && opts.Bump == BumpNone {
		return nil, fmt.Errorf("no version bump requested")
	}

	plan := &Plan{}
	changes := make(map[*workspace.Package]*Change, len(selected))
	queue := make([]*workspace.Package, 0, len(selected))
	warned := make(map[string]struct{})

	warn := func(format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		if _, ok := warned[msg]; ok {
			return
		}
		warned[msg] = struct{}{}
		plan.Warnings = append(plan.Warnings, msg)
	}

	for _, pkg := range selected {
		if pkg.Private.Bool() {
			continue
		}
		ch, err := ensureChange(changes, pkg)
		if err != nil {
			return nil, err
		}
		ch.Requested = true
		if opts.Explicit != nil {
			ch.To = opts.Explicit
		} else {
			to, err := Next(ch.From, opts.Bump, opts.Preid)
			if err != nil {
				return nil, fmt.Errorf("bump %s: %w", pkg.Name, err)
			}
			ch.To = to
		}
		queue = append(queue, pkg)
	}
	if len(changes) == 0 {
		return nil, fmt.Errorf("no package to bump: the selected packages are private, pass --include-private to bump them")
	}

	dependents := buildDependents(ws)

	for len(queue) > 0 {
		target := queue[0]
		queue = queue[1:]
		ch := changes[target]
		if ch == nil {
			continue
		}
		for _, dr := range dependents[target] {
			if err := propagate(changes, &queue, dr, ch.To, opts, warn); err != nil {
				return nil, err
			}
		}
	}

	plan.Changes = make([]*Change, 0, len(changes))
	for _, ch := range changes {
		plan.Changes = append(plan.Changes, ch)
	}
	slices.SortFunc(plan.Changes, func(a, b *Change) int {
		return strings.Compare(a.Pkg.Name, b.Pkg.Name)
	})
	return plan, nil
}

func propagate(changes map[*workspace.Package]*Change, queue *[]*workspace.Package, dep dependent, newVersion *semver.Version, opts Options, warn func(string, ...any)) error {
	if dep.decl.mode&deps.ModePeer != 0 && dep.decl.mode&(deps.ModeProd|deps.ModeDev|deps.ModeOptional) == 0 {
		warn("%s: peer dependency %s %q is not updated automatically", dep.pkg.Name, dep.decl.alias, dep.decl.value)
		return nil
	}

	switch ClassifyRange(dep.decl.value) {
	case RangeLocal, RangeRemote:
		return nil
	case RangeUnknown:
		warn("%s: cannot update %s %q automatically", dep.pkg.Name, dep.decl.alias, dep.decl.value)
		return nil
	case RangeWorkspace:
		value, ok := rewriteWorkspaceValue(dep.decl.alias, dep.decl.value, newVersion)
		if !ok {
			warn("%s: cannot update %s %q automatically", dep.pkg.Name, dep.decl.alias, dep.decl.value)
			return nil
		}
		if value == "" {
			// "^", "~" and "*" follow the local version, nothing to write.
			return nil
		}
		ch, err := ensureChange(changes, dep.pkg)
		if err != nil {
			return err
		}
		setRangeUpdate(ch, dep.decl.alias, value)
		return nil
	}

	if SatisfiesRange(dep.decl.value, newVersion) {
		return nil
	}
	value, ok := RewriteRange(dep.decl.value, newVersion)
	if !ok {
		warn("%s: cannot update %s %q automatically", dep.pkg.Name, dep.decl.alias, dep.decl.value)
		return nil
	}
	if !IsSimpleRange(dep.decl.value) {
		warn("%s: %s %q rewritten as %q", dep.pkg.Name, dep.decl.alias, dep.decl.value, value)
	}
	ch, err := ensureChange(changes, dep.pkg)
	if err != nil {
		return err
	}
	setRangeUpdate(ch, dep.decl.alias, value)

	if opts.Dependents == BumpNone || dep.pkg.Private.Bool() || ch.Requested || ch.VersionChanged() {
		return nil
	}
	to, err := Next(ch.From, opts.Dependents, opts.Preid)
	if err != nil {
		return fmt.Errorf("bump %s: %w", dep.pkg.Name, err)
	}
	ch.To = to
	*queue = append(*queue, dep.pkg)
	return nil
}

func ensureChange(changes map[*workspace.Package]*Change, pkg *workspace.Package) (*Change, error) {
	if ch, ok := changes[pkg]; ok {
		return ch, nil
	}
	from, err := semver.NewVersion(pkg.Version)
	if err != nil {
		return nil, fmt.Errorf("invalid version %q of %s: %w", pkg.Version, pkg.Name, err)
	}
	ch := &Change{Pkg: pkg, From: from, To: from}
	changes[pkg] = ch
	return ch, nil
}

func setRangeUpdate(ch *Change, alias, value string) {
	if ch.RangeUpdates == nil {
		ch.RangeUpdates = make(map[string]string)
	}
	ch.RangeUpdates[alias] = value
}

// rewriteWorkspaceValue returns the new workspace dependency value, or "" when the declared value already follows the local version.
// And false when the declared value cannot be rewritten.
func rewriteWorkspaceValue(alias, value string, newVersion *semver.Version) (string, bool) {
	spec, err := specifier.Parse(specifier.JoinAlias(alias, value))
	if err != nil {
		return "", false
	}
	wsSpec, ok := spec.(*specifier.WorkspaceSpecifier)
	if !ok {
		return "", false
	}
	switch wsSpec.Version {
	case "", "*", "^", "~":
		return "", true
	}
	if v, err := semver.StrictNewVersion(wsSpec.Version); err == nil {
		if v.Equal(newVersion) {
			return "", true
		}
		return wsSpec.WithVersion(newVersion.String()).String(), true
	}
	if SatisfiesRange(wsSpec.Version, newVersion) {
		return "", true
	}
	next, ok := RewriteRange(wsSpec.Version, newVersion)
	if !ok {
		return "", false
	}
	return wsSpec.WithVersion(next).String(), true
}

func buildDependents(ws *workspace.Workspace) map[*workspace.Package][]dependent {
	result := make(map[*workspace.Package][]dependent)
	for _, pkg := range ws.Packages() {
		for alias, meta := range pkg.DependenciesMeta(allModes) {
			target, ok := resolveInternal(ws, alias, meta.Version)
			if !ok || target == pkg {
				continue
			}
			result[target] = append(result[target], dependent{
				pkg:  pkg,
				decl: depDecl{alias: alias, mode: meta.Mode, value: meta.Version},
			})
		}
	}
	return result
}

// resolveInternal maps a dependency declaration to a workspace package, if it points at one.
func resolveInternal(ws *workspace.Workspace, alias, value string) (*workspace.Package, bool) {
	spec, err := specifier.Parse(specifier.JoinAlias(alias, value))
	if err != nil {
		return nil, false
	}
	switch s := spec.(type) {
	case *specifier.WorkspaceSpecifier:
		if s.Name != "" {
			return ws.NameOf(s.Name)
		}
		return ws.NameOf(alias)
	case *specifier.LinkSpecifier:
		return ws.PathOf(s.Path)
	case *specifier.RegistrySpecifier:
		if s.Name != "" {
			if pkg, ok := ws.NameOf(s.Name); ok {
				return pkg, true
			}
		}
		return ws.NameOf(alias)
	default:
		return nil, false
	}
}
