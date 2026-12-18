package policy

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// 0.3.5 fix: `flutter test` in a repo without a .gitignore leaves .dart_tool/ and
// build/ untracked; they entered snapshots and Builder reports were refused. Known tool
// output is left out. Directories with a common name (build, target) count only next
// to the manifest of a tool that writes them.
func TestM35ToolArtifacts(t *testing.T) {
	root := t.TempDir()
	for _, f := range []string{"pubspec.yaml", "rust/Cargo.toml"} {
		os.MkdirAll(filepath.Dir(filepath.Join(root, f)), 0o755)
		os.WriteFile(filepath.Join(root, f), []byte("x"), 0o644)
	}
	files := []string{
		".dart_tool/package_config.json", "build/unit_test_assets/AssetManifest.json",
		".flutter-plugins-dependencies", "lib/main.dart", "pubspec.lock",
		"web/node_modules/a/index.js", "py/pkg/__pycache__/m.cpython-312.pyc", "py/.pytest_cache/v/x",
		"rust/target/debug/app", "go/build/gen.go", "target/notes.txt", "src/build.dart", "",
	}
	got := ToolArtifacts(root, files)
	want := []string{
		".dart_tool/package_config.json", "build/unit_test_assets/AssetManifest.json",
		".flutter-plugins-dependencies", "web/node_modules/a/index.js",
		"py/pkg/__pycache__/m.cpython-312.pyc", "py/.pytest_cache/v/x", "rust/target/debug/app",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
}

func TestM35LockfileManifest(t *testing.T) {
	cases := map[string]string{
		"pubspec.lock": "pubspec.yaml", "app/package-lock.json": "app/package.json", "yarn.lock": "package.json",
		"go.sum": "go.mod", "x/Cargo.lock": "x/Cargo.toml", "poetry.lock": "pyproject.toml", "main.dart": "",
	}
	for lock, want := range cases {
		if got := LockfileManifest(lock); got != want {
			t.Errorf("%s: %q want %q", lock, got, want)
		}
	}
}
