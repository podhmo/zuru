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
	declared map[string]string
}

func (r *tracingResolver) Locate(ctx context.Context, fromDir, importPath string) (*resolve.PackageMeta, error) {
	meta, err := r.inner.Locate(ctx, fromDir, importPath)
	if err != nil && fromDir == "" {
		if _, declared := r.declared[importPath]; !declared {
			// Host bindings speculatively look up source twins for type metadata.
			// A miss materializes no package and can still leave the host binding
			// usable, so it is not a user-facing load failure.
			return meta, err
		}
	}
	data := map[string]any{
		"operation":             "locate",
		"requested_import_path": importPath,
		"from_dir":              filepath.ToSlash(fromDir),
	}
	if err != nil {
		data["error"] = events.ErrorData("load", importPath, err)["error"]
	} else if meta != nil {
		data["resolved_import_path"] = meta.ImportPath
		data["dir"] = filepath.ToSlash(meta.Dir)
		data["files"] = slashAll(meta.GoFiles)
		data["standard"] = meta.Standard
		data["origin"] = r.classify(importPath, fromDir)
	}
	r.emitter.Emit("load.package", data)
	return meta, err
}

func (r *tracingResolver) LocateDir(ctx context.Context, dir string) (*resolve.PackageMeta, error) {
	meta, err := r.inner.LocateDir(ctx, dir)
	r.emitMaterialization("locate_dir", dir, meta, err)
	return meta, err
}

func (r *tracingResolver) LocateFiles(ctx context.Context, files []string) (*resolve.PackageMeta, error) {
	meta, err := r.inner.LocateFiles(ctx, files)
	r.emitMaterialization("locate_files", "", meta, err)
	return meta, err
}

func (r *tracingResolver) emitMaterialization(operation, dir string, meta *resolve.PackageMeta, err error) {
	data := map[string]any{"operation": operation, "origin": "user-source"}
	if dir != "" {
		data["from_dir"] = filepath.ToSlash(dir)
	}
	if err != nil {
		data["error"] = events.ErrorData("load", operation, err)["error"]
	} else if meta != nil {
		data["resolved_import_path"] = meta.ImportPath
		data["dir"] = filepath.ToSlash(meta.Dir)
		data["files"] = slashAll(meta.GoFiles)
		data["standard"] = meta.Standard
	}
	r.emitter.Emit("load.package", data)
}

func (r *tracingResolver) classify(importPath, fromDir string) string {
	class, declared := r.declared[importPath]
	if declared && class == "host-bound" {
		return "host-bound"
	}
	if declared {
		if fromDir == "" {
			return "ambiguous"
		}
		return "user-source"
	}
	if fromDir == "" {
		return "host-internal"
	}
	return "ambiguous"
}

func slashAll(paths []string) []string {
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		out = append(out, filepath.ToSlash(p))
	}
	return out
}
