package sourceaccess

import (
	"context"
	"io/fs"
	"path"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
)

func (a *Access) PackageDirectories(ctx context.Context, rootID, relative string, options pluginproto.ImportOptions) (PackageDirectories, error) {
	ctx, cancel := context.WithTimeout(ctx, PackageReadTimeout)
	defer cancel()
	r, scope, err := a.openPackageResource(ctx, rootID, relative, options)
	if err != nil {
		return PackageDirectories{}, err
	}
	defer r.close()
	remote := a.roots[rootID].Remote()
	f, err := r.files.Open(relative)
	if err != nil {
		return PackageDirectories{}, packageFailure("SOURCE_OFFLINE", "Package directory is unavailable")
	}
	original, err := f.Stat()
	if err != nil || !original.IsDir() {
		f.Close()
		return PackageDirectories{}, packageFailure("INVALID_ARGUMENT", "Package path must select a directory")
	}
	list, err := readPackageDirectory(ctx, f, remote, MaxPackageNodes)
	if remote {
		f.Close()
	} else {
		defer f.Close()
	}
	if err != nil {
		return PackageDirectories{}, err
	}
	result := PackageDirectories{Path: relative, Directories: []PackageDirectory{}}
	for _, entry := range list.entries {
		if err := ctx.Err(); err != nil {
			return PackageDirectories{}, err
		}
		child := path.Join(relative, entry.Name())
		if entry.Type()&fs.ModeSymlink != 0 {
			return PackageDirectories{}, packageFailure("ACCESS_DENIED", "Linked package entries are not allowed")
		}
		if !entry.IsDir() {
			continue
		}
		info, err := r.stat(child)
		if err != nil || !info.IsDir() || info.Mode()&fs.ModeSymlink != 0 {
			return PackageDirectories{}, packageFailure("RESOURCE_CHANGED", "Package directory entry changed")
		}
		if !ValidPackagePath(child) {
			return PackageDirectories{}, packageFailure("INVALID_ARGUMENT", "Package contains an ambiguous directory name")
		}
		if pluginproto.Excludes(scope.ExcludePatterns, child) {
			continue
		}
		excluded, err := excludedByPolicy(r.stat, scope, child, info)
		if err != nil {
			return PackageDirectories{}, packageFailure("SOURCE_OFFLINE", "Package exclusion state is unavailable")
		}
		if excluded {
			continue
		}
		if len(result.Directories) >= MaxPackageDirectories {
			return PackageDirectories{}, packageFailure("RATE_LIMITED", "Directory count exceeds limit")
		}
		result.Directories = append(result.Directories, PackageDirectory{Name: entry.Name(), Path: child})
	}
	if err := list.verify(ctx, r, f, remote, relative); err != nil {
		return PackageDirectories{}, err
	}
	actual, err := r.stat(relative)
	if err != nil || !samePackageObject(remote, original, actual) {
		return PackageDirectories{}, packageFailure("RESOURCE_CHANGED", "Package directory was replaced during enumeration")
	}
	if err = a.verifyPackagePath(ctx, rootID, relative, options); err != nil {
		return PackageDirectories{}, err
	}
	return result, nil
}
