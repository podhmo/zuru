package main

import (
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"github.com/podhmo/minigo"
	"github.com/podhmo/minigo/resolve"
)

type result struct {
	GoVersion string        `json:"go_version"`
	Corpus    corpusSummary `json:"corpus"`
	Actual    actualClosure `json:"actual"`
	Profiles  []sizeProfile `json:"profiles"`
}

type corpusSummary struct {
	TaskSourceFiles      int      `json:"task_source_files"`
	ContractFixtures     int      `json:"contract_fixtures"`
	DirectStdlibImports  []string `json:"direct_stdlib_imports"`
	SourceOnlyImports    []string `json:"source_only_imports"`
	ObservedRuntimeLoads []string `json:"observed_runtime_loads"`
}

type packageStat struct {
	Path  string `json:"path"`
	Files int    `json:"files"`
	Bytes int    `json:"bytes"`
}

type actualClosure struct {
	SeedImports  []string      `json:"seed_imports"`
	PackageCount int           `json:"package_count"`
	FileCount    int           `json:"file_count"`
	SourceBytes  int           `json:"source_bytes"`
	Packages     []packageStat `json:"packages"`
}

type sizeProfile struct {
	Name                    string   `json:"name"`
	SeedImports             []string `json:"seed_imports"`
	PackageCount            int      `json:"package_count"`
	FileCount               int      `json:"file_count"`
	SourceBytes             int      `json:"source_bytes"`
	BaselineZuruBinaryBytes int      `json:"baseline_zuru_binary_bytes"`
	EmbeddedZuruBinaryBytes int      `json:"embedded_zuru_binary_bytes"`
	EmbeddingDeltaBytes     int      `json:"embedding_delta_bytes"`
	PayloadOverheadBytes    int      `json:"payload_overhead_bytes"`
}

type packageInfo struct {
	meta  *resolve.PackageMeta
	bytes int
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	root := "../.."
	if len(os.Args) > 1 {
		root = os.Args[1]
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	zuru := "zuru"
	if len(os.Args) > 2 {
		zuru = os.Args[2]
	}
	zuru, err = executablePath(zuru)
	if err != nil {
		return err
	}

	engine := minigo.NewEngine(absRoot)
	resolver, err := resolve.NewGoScanResolver(absRoot, resolve.BuildConfig{})
	if err != nil {
		return err
	}

	imports, corpus, err := collectCorpusImports(absRoot)
	if err != nil {
		return err
	}
	observed, err := observeRuntimeLoads(absRoot, zuru)
	if err != nil {
		return err
	}
	corpus.ObservedRuntimeLoads = observed

	sourceOnly := map[string]bool{}
	for path := range imports {
		if engine.BoundOf(path) == nil {
			sourceOnly[path] = true
		}
	}
	corpus.SourceOnlyImports = sortedKeys(sourceOnly)

	seedSet := map[string]bool{}
	for _, path := range corpus.SourceOnlyImports {
		seedSet[path] = true
	}
	for _, path := range observed {
		seedSet[path] = true
	}
	actualSeeds := sortedKeys(seedSet)
	actualPackages, err := sourceClosure(resolver, engine, actualSeeds)
	if err != nil {
		return err
	}
	actualStats := statsFor(actualPackages)

	work, err := os.MkdirTemp("", "zuru-embed-estimate-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	sourceCopy := filepath.Join(work, "repo")
	if err := copyZuruSource(absRoot, sourceCopy); err != nil {
		return err
	}
	baselineBinary := filepath.Join(work, "zuru-baseline")
	if err := goBuild(sourceCopy, baselineBinary); err != nil {
		return err
	}
	baselineSize := fileSize(baselineBinary)

	out := result{
		GoVersion: strings.TrimSpace(runtimeGoVersion()),
		Corpus:    corpus,
		Actual: actualClosure{
			SeedImports:  actualSeeds,
			PackageCount: len(actualPackages),
			FileCount:    actualStats.files,
			SourceBytes:  actualStats.bytes,
			Packages:     actualStats.packages,
		},
	}
	profiles := []struct {
		name  string
		seeds []string
	}{
		{name: "actual-observed", seeds: actualSeeds},
		{name: "sensitivity-log", seeds: appendCopy(actualSeeds, "log")},
		{name: "sensitivity-database-sql", seeds: appendCopy(actualSeeds, "database/sql")},
		{name: "sensitivity-net-http", seeds: appendCopy(actualSeeds, "net/http")},
	}
	for _, spec := range profiles {
		pkgs, err := sourceClosure(resolver, engine, uniqueSorted(spec.seeds))
		if err != nil {
			return err
		}
		profile, err := measureProfile(spec.name, uniqueSorted(spec.seeds), pkgs, sourceCopy, baselineSize, work)
		if err != nil {
			return err
		}
		out.Profiles = append(out.Profiles, profile)
	}

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(out)
}

func executablePath(path string) (string, error) {
	if !strings.ContainsAny(path, `/\\`) {
		if resolved, err := exec.LookPath(path); err == nil {
			return resolved, nil
		}
		return path, nil
	}
	return filepath.Abs(path)
}

func collectCorpusImports(root string) (map[string]bool, corpusSummary, error) {
	imports := map[string]bool{}
	summary := corpusSummary{}
	var exampleFiles []string
	if err := filepath.WalkDir(filepath.Join(root, "examples"), func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".go") && !strings.HasSuffix(entry.Name(), "_test.go") {
			exampleFiles = append(exampleFiles, path)
		}
		return nil
	}); err != nil {
		return nil, summary, err
	}
	for _, path := range exampleFiles {
		if !strings.Contains(readFileHead(path, 160), "//go:build task") {
			continue
		}
		fileImports, err := parseImports(path, nil)
		if err != nil {
			return nil, summary, err
		}
		summary.TaskSourceFiles++
		for _, path := range fileImports {
			if isStdlibImport(path) {
				imports[path] = true
			}
		}
	}
	rootTaskfile := filepath.Join(root, "Taskfile.go")
	if fileImports, err := parseImports(rootTaskfile, nil); err == nil {
		summary.TaskSourceFiles++
		for _, path := range fileImports {
			if isStdlibImport(path) {
				imports[path] = true
			}
		}
	}

	fixtureImports, fixtures, err := contractFixtureImports(root)
	if err != nil {
		return nil, summary, err
	}
	summary.ContractFixtures = fixtures
	for path := range fixtureImports {
		imports[path] = true
	}
	summary.DirectStdlibImports = sortedKeys(imports)
	return imports, summary, nil
}

func parseImports(path string, src []byte) ([]string, error) {
	var source any
	if src != nil {
		source = src
	}
	file, err := parser.ParseFile(token.NewFileSet(), path, source, parser.ImportsOnly)
	if err != nil {
		return nil, fmt.Errorf("parse imports %s: %w", path, err)
	}
	var out []string
	for _, spec := range file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		out = append(out, path)
	}
	return out, nil
}

func contractFixtureImports(root string) (map[string]bool, int, error) {
	out := map[string]bool{}
	files, err := filepath.Glob(filepath.Join(root, "cmd", "zuru", "*_test.go"))
	if err != nil {
		return nil, 0, err
	}
	seenSources := map[string]bool{}
	count := 0
	for _, path := range files {
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return nil, 0, err
		}
		ast.Inspect(file, func(node ast.Node) bool {
			lit, ok := node.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			source, err := strconv.Unquote(lit.Value)
			if err != nil || !strings.Contains(source, "package ") || seenSources[source] {
				return true
			}
			imports, err := parseImports("fixture.go", []byte(source))
			if err != nil {
				return true
			}
			seenSources[source] = true
			count++
			for _, path := range imports {
				if isStdlibImport(path) {
					out[path] = true
				}
			}
			return true
		})
	}
	return out, count, nil
}

func observeRuntimeLoads(root, zuru string) ([]string, error) {
	tmp, err := os.MkdirTemp("", "zuru-stdlib-observe-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	source := filepath.Join(root, "examples", "01-taskfile-basics", "Taskfile.go")
	target := filepath.Join(tmp, "Taskfile.go")
	if err := copyFile(source, target, 0644); err != nil {
		return nil, err
	}
	cmd := exec.Command(zuru, "--format=jsonl", "run", "-f", target)
	cmd.Dir = tmp
	output, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("observe zuru run: %w\n%s", err, output)
	}
	loads := map[string]bool{}
	for _, line := range strings.Split(string(output), "\n") {
		if !strings.Contains(line, `"type":"load.package"`) || !strings.Contains(line, `"standard":true`) {
			continue
		}
		var ev struct {
			Data struct {
				Resolved  string `json:"resolved_import_path"`
				Requested string `json:"requested_import_path"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}
		path := ev.Data.Resolved
		if path == "" {
			path = ev.Data.Requested
		}
		if path != "" {
			loads[path] = true
		}
	}
	return sortedKeys(loads), nil
}

func sourceClosure(resolver resolve.Resolver, engine *minigo.Engine, seeds []string) (map[string]packageInfo, error) {
	out := map[string]packageInfo{}
	queue := append([]string(nil), seeds...)
	queued := map[string]bool{}
	for _, seed := range seeds {
		queued[seed] = true
	}
	for len(queue) > 0 {
		path := queue[0]
		queue = queue[1:]
		if _, ok := out[path]; ok {
			continue
		}
		meta, err := locateSourcePackage(resolver, path)
		if err != nil {
			return nil, fmt.Errorf("locate %s: %w", path, err)
		}
		if !meta.Standard {
			continue
		}
		bytes := 0
		for _, file := range meta.GoFiles {
			info, err := os.Stat(file)
			if err != nil {
				return nil, err
			}
			bytes += int(info.Size())
		}
		out[path] = packageInfo{meta: meta, bytes: bytes}
		for _, file := range meta.GoFiles {
			imports, err := parseImports(file, nil)
			if err != nil {
				return nil, err
			}
			for _, imported := range imports {
				if imported == "C" || !isSourcePackageImport(imported) || engine.BoundOf(imported) != nil {
					continue
				}
				if !queued[imported] {
					queued[imported] = true
					queue = append(queue, imported)
				}
			}
		}
	}
	return out, nil
}

type closureStats struct {
	files    int
	bytes    int
	packages []packageStat
}

func statsFor(packages map[string]packageInfo) closureStats {
	out := closureStats{}
	for _, path := range sortedInfoKeys(packages) {
		info := packages[path]
		out.files += len(info.meta.GoFiles)
		out.bytes += info.bytes
		out.packages = append(out.packages, packageStat{Path: path, Files: len(info.meta.GoFiles), Bytes: info.bytes})
	}
	return out
}

func measureProfile(name string, seeds []string, packages map[string]packageInfo, sourceCopy string, baselineSize int, work string) (sizeProfile, error) {
	stats := statsFor(packages)
	profile := sizeProfile{
		Name:                    name,
		SeedImports:             seeds,
		PackageCount:            len(packages),
		FileCount:               stats.files,
		SourceBytes:             stats.bytes,
		BaselineZuruBinaryBytes: baselineSize,
	}
	if len(packages) == 0 {
		profile.EmbeddedZuruBinaryBytes = baselineSize
		return profile, nil
	}
	assetsRoot := filepath.Join(sourceCopy, "cmd", "zuru", "stdlib")
	if err := os.RemoveAll(assetsRoot); err != nil {
		return profile, err
	}
	for _, path := range sortedInfoKeys(packages) {
		for _, source := range packages[path].meta.GoFiles {
			target := filepath.Join(assetsRoot, path, filepath.Base(source))
			if err := copyFile(source, target, 0644); err != nil {
				return profile, err
			}
		}
	}
	embedSource := `package main

import "embed"

//go:embed all:stdlib
var embeddedStdlibEstimateAssets embed.FS

var embeddedStdlibEstimateEntries, embeddedStdlibEstimateErr = embeddedStdlibEstimateAssets.ReadDir("stdlib")
`
	if err := os.WriteFile(filepath.Join(sourceCopy, "cmd", "zuru", "embedded_stdlib_estimate_assets.go"), []byte(embedSource), 0644); err != nil {
		return profile, err
	}
	output := filepath.Join(work, "embedded-"+strings.ReplaceAll(name, "/", "-"))
	if err := goBuild(sourceCopy, output); err != nil {
		return profile, err
	}
	profile.EmbeddedZuruBinaryBytes = fileSize(output)
	profile.EmbeddingDeltaBytes = profile.EmbeddedZuruBinaryBytes - baselineSize
	profile.PayloadOverheadBytes = profile.EmbeddingDeltaBytes - stats.bytes
	return profile, nil
}

func copyZuruSource(root, target string) error {
	for _, name := range []string{"go.mod", "go.sum"} {
		if err := copyFile(filepath.Join(root, name), filepath.Join(target, name), 0644); err != nil {
			return err
		}
	}
	for _, dir := range []string{"cmd", "internal", "task"} {
		if err := copyDir(filepath.Join(root, dir), filepath.Join(target, dir)); err != nil {
			return err
		}
	}
	return nil
}

func copyDir(source, target string) error {
	return filepath.WalkDir(source, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		out := filepath.Join(target, rel)
		if entry.IsDir() {
			return os.MkdirAll(out, 0755)
		}
		return copyFile(path, out, 0644)
	})
}

func goBuild(dir, output string) error {
	cmd := exec.Command("go", "build", "-trimpath", "-o", output, "./cmd/zuru")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("go build in %s: %w\n%s", dir, err, out)
	}
	return nil
}

func copyFile(source, target string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		return err
	}
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

func locateSourcePackage(resolver resolve.Resolver, path string) (*resolve.PackageMeta, error) {
	meta, err := resolver.Locate(context.Background(), "", path)
	if err == nil {
		return meta, nil
	}
	if dir, ok := vendoredStdlibDir(path); ok {
		return resolve.ReadPackageFiles(dir, path, resolve.BuildConfig{})
	}
	return nil, err
}

func isSourcePackageImport(path string) bool {
	if isStdlibImport(path) {
		return true
	}
	_, ok := vendoredStdlibDir(path)
	return ok
}

func vendoredStdlibDir(path string) (string, bool) {
	if !strings.HasPrefix(path, "golang.org/x/") {
		return "", false
	}
	dir := filepath.Join(goroot(), "src", "vendor", filepath.FromSlash(path))
	info, err := os.Stat(dir)
	return dir, err == nil && info.IsDir()
}

func goroot() string {
	if root := runtime.GOROOT(); root != "" {
		return root
	}
	out, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func isStdlibImport(path string) bool {
	first := strings.Split(path, "/")[0]
	return !strings.Contains(first, ".")
}

func sortedKeys(values map[string]bool) []string {
	out := make([]string, 0, len(values))
	for value := range values {
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}

func sortedInfoKeys(values map[string]packageInfo) []string {
	out := make([]string, 0, len(values))
	for value := range values {
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}

func uniqueSorted(values []string) []string {
	set := map[string]bool{}
	for _, value := range values {
		set[value] = true
	}
	return sortedKeys(set)
}

func appendCopy(values []string, extra string) []string {
	out := append([]string(nil), values...)
	return append(out, extra)
}

func fileSize(path string) int {
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return int(info.Size())
}

func readFileHead(path string, n int) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	if len(data) > n {
		data = data[:n]
	}
	return string(data)
}

func runtimeGoVersion() string {
	out, err := exec.Command("go", "version").Output()
	if err != nil {
		return "unknown"
	}
	return string(out)
}
