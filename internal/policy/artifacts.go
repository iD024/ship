package policy

import (
	"os"
	"path"
	"path/filepath"
	"strings"
)

// 0.3.5: tool output that never counts as work. A check like `flutter test` or
// `npm test` writes caches into the repository; without a .gitignore they used to enter
// snapshots, void the proof the check had just produced, and fail a Builder's report as
// "files outside this task". Only untracked files are ever passed in: a tracked file is
// work wherever it lives.

// artifactDirs are directories only tools write, whatever the project.
var artifactDirs = map[string]bool{
	".dart_tool": true, "node_modules": true, "__pycache__": true, ".pytest_cache": true,
	".mypy_cache": true, ".ruff_cache": true, ".tox": true, ".gradle": true, ".next": true,
	".nuxt": true, ".turbo": true, ".svelte-kit": true, ".parcel-cache": true,
}

// artifactFiles are file names only tools write.
var artifactFiles = map[string]bool{
	".flutter-plugins": true, ".flutter-plugins-dependencies": true, ".packages": true,
}

// markedDirs are common directory names that count as tool output only next to the
// manifest of a tool that writes them there.
var markedDirs = map[string][]string{
	"build":  {"pubspec.yaml", "build.gradle", "build.gradle.kts", "settings.gradle", "settings.gradle.kts"},
	"target": {"Cargo.toml", "pom.xml"},
	".build": {"Package.swift"},
}

// ToolArtifacts returns the files, of the untracked files given (slash-separated,
// relative to root), that are tool output, in the order given.
func ToolArtifacts(root string, files []string) []string {
	var out []string
	marked := map[string]bool{} // dir -> has a marker, cached per directory
	hasMarker := func(dir, name string) bool {
		key := dir + "\x00" + name
		if v, ok := marked[key]; ok {
			return v
		}
		v := false
		for _, m := range markedDirs[name] {
			if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(dir), m)); err == nil {
				v = true
				break
			}
		}
		marked[key] = v
		return v
	}
	for _, f := range files {
		if f == "" {
			continue
		}
		segs := strings.Split(f, "/")
		hit := artifactFiles[segs[len(segs)-1]] || strings.HasSuffix(f, ".pyc")
		for i := 0; i < len(segs)-1 && !hit; i++ {
			s := segs[i]
			if artifactDirs[s] {
				hit = true
			} else if _, ok := markedDirs[s]; ok && hasMarker(strings.Join(segs[:i], "/"), s) {
				hit = true
			}
		}
		if hit {
			out = append(out, f)
		}
	}
	return out
}

// lockfiles maps a lockfile's name to its manifest's, in the same directory.
var lockfiles = map[string]string{
	"pubspec.lock": "pubspec.yaml", "package-lock.json": "package.json", "yarn.lock": "package.json",
	"pnpm-lock.yaml": "package.json", "bun.lockb": "package.json", "bun.lock": "package.json",
	"go.sum": "go.mod", "Cargo.lock": "Cargo.toml", "poetry.lock": "pyproject.toml", "uv.lock": "pyproject.toml",
	"Gemfile.lock": "Gemfile", "composer.lock": "composer.json", "Package.resolved": "Package.swift",
}

// LockfileManifest returns the manifest a lockfile belongs to ("" if p is not a
// lockfile). A task that may write the manifest may write its lockfile: the tool
// regenerates one from the other.
func LockfileManifest(p string) string {
	m, ok := lockfiles[path.Base(p)]
	if !ok {
		return ""
	}
	if d := path.Dir(p); d != "." {
		return d + "/" + m
	}
	return m
}
