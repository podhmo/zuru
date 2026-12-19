package runner

import (
	"context"
	"path/filepath"

	"github.com/podhmo/minigo/resolve"
	"github.com/podhmo/zuru/internal/events"
)

type tracingResolver struct {
	inner    *resolve.GoScanResolver
	emitter  *events.Emitter
	declared map[string]bool
}

func (r *tracingResolver) Locate(ctx context.Context, fromDir, importPath string) (*resolve.PackageMeta, error) {
	meta, err := r.inner.Locate(ctx, fromDir, importPath)
	data := map[string]any{
		"operation":             "locate",
		"requested_import_path": importPath,
		"from_dir":              filepath.ToSlash(fromDir),
	}
	if err != nil {
		data["error"] = events.ErrorData("load", importPath, err)["error"]
	} else {
		data["resolved_import_path"] = meta.ImportPath
		data["dir"] = filepath.ToSlash(meta.Dir)
		data["files"] = slashAll(meta.GoFiles)
		data["standard"] = meta.Standard
		data["origin"] = r.origin(importPath, fromDir)
	}
	r.emitter.Emit("load.package", data)
	return meta, err
}

func (r *tracingResolver) LocateDir(ctx context.Context, dir string) (*resolve.PackageMeta, error) {
	return r.inner.LocateDir(ctx, dir)
}

func (r *tracingResolver) LocateFiles(ctx context.Context, files []string) (*resolve.PackageMeta, error) {
	return r.inner.LocateFiles(ctx, files)
}

func (r *tracingResolver) origin(importPath, fromDir string) string {
	if r.declared[importPath] {
		if fromDir == "" {
			return "unknown"
		}
		return "user"
	}
	if fromDir == "" {
		return "host-internal"
	}
	return "transitive"
}

func slashAll(paths []string) []string {
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		out = append(out, filepath.ToSlash(p))
	}
	return out
}
