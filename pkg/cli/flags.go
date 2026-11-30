package cli

import (
	"runtime"

	"github.com/startracex/wangpkg/pkg/npmconfig"
	"github.com/startracex/wangpkg/pkg/platform"
	"github.com/urfave/cli/v2"
)

var (
	flagRecursive = &cli.BoolFlag{
		Name:    "recursive",
		Aliases: []string{"r"},
		Usage:   "recursive filter workspace packages.",
	}
	flagWorkspaceRoot = &cli.BoolFlag{
		Name:    "workspace-root",
		Aliases: []string{"w"},
		Usage:   "workspace root directory.",
	}
	flagFilter = &cli.StringSliceFlag{
		Name:    "filter",
		Aliases: []string{"f"},
		Usage:   "filter the packages in the workspace.",
	}
	flagParallel = &cli.BoolFlag{
		Name:  "parallel",
		Usage: "run in all packages concurrently, ignoring dependency order.",
	}
	flagOutput = &cli.StringFlag{
		Name:    "output",
		Aliases: []string{"o"},
		Usage:   "output directory",
	}
	flagDev = &cli.BoolFlag{
		Name:    "dev",
		Aliases: []string{"D"},
		Usage:   "save package as devDependencies.",
	}
	flagOptional = &cli.BoolFlag{
		Name:    "optional",
		Aliases: []string{"O"},
		Usage:   "save package as optionalDependencies.",
	}
	flagPeer = &cli.BoolFlag{
		Name:    "peer",
		Aliases: []string{"E"},
		Usage:   "save package as peerDependencies.",
	}
	flagProd = &cli.BoolFlag{
		Name:    "prod",
		Aliases: []string{"P"},
		Usage:   "save package as dependency.",
	}
	flagOs = &cli.StringFlag{
		Name:    "os",
		Usage:   "os to install package.",
		Aliases: []string{"platform"},
		Value:   platform.Platform{}.V8OS(),
	}
	flagArch = &cli.StringFlag{
		Name:    "arch",
		Usage:   "arch to install package.",
		Aliases: []string{"cpu"},
		Value:   platform.Platform{}.V8Arch(),
	}
	flagLibc = &cli.StringFlag{
		Name:  "libc",
		Usage: "libc to install package.",
		Value: platform.DetectLibc(),
	}
	flagConcurrency = &cli.IntFlag{
		Name:  "concurrency",
		Usage: "max concurrency.",
		Value: runtime.NumCPU() * 2,
	}
	flagNoPeer = &cli.BoolFlag{
		Name:  "no-peer",
		Usage: "no peer dependencies.",
	}
	flagLocked = &cli.BoolFlag{
		Name:  "locked",
		Usage: "ensure lockfile is locked",
	}
	flagUpdate = &cli.BoolFlag{
		Name:    "update",
		Aliases: []string{"u"},
		Usage:   "upgrade dependencies to the latest versions that satisfy their ranges.",
	}
	flagLatest = &cli.BoolFlag{
		Name:  "latest",
		Usage: "upgrade dependencies to the highest published version, ignoring ranges.",
	}
	flagOffline = &cli.BoolFlag{
		Name:  "offline",
		Usage: "install only from the local store and metadata cache; never touch the network.",
	}
	flagSize = &cli.IntFlag{
		Name:  "size",
		Usage: "size to search packages.",
		Value: 10,
	}
	flagLocationFlag_Project = &cli.StringFlag{
		Name:  "location",
		Usage: "location of the npmrc file.",
		Value: npmconfig.LocationProject,
	}
	flagLocationFlag_User = &cli.StringFlag{
		Name:  "location",
		Usage: "location of the npmrc file.",
		Value: npmconfig.LocationUser,
	}
	publishFlagTag = &cli.StringFlag{
		Name:  "tag",
		Value: "latest",
	}
	versionFlagPreid = &cli.StringFlag{
		Name:  "preid",
		Usage: "prerelease identifier.",
	}
	versionFlagCascade = &cli.StringFlag{
		Name:  "cascade",
		Usage: "bump applied to packages that depend on a bumped package.",
		Value: "patch",
	}
	publishFlagAccess = &cli.StringFlag{
		Name: "access",
	}
	publishFlagProvenance = &cli.BoolFlag{
		Name:  "provenance",
		Usage: "publish with Sigstore provenance.",
	}
)
