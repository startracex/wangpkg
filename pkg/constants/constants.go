package constants

// Version lives in version_gen.go: scripts/prepare generates it from npm/wangpkg/package.json,
// so the reported version and the published npm package can never drift apart.
const (
	AppName             = "wangpkg"
	UserConfigDirName   = "." + AppName
	ModulesStoreDirName = "." + AppName
	ModulesDirName      = "node_modules"
)
