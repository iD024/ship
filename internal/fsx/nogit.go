package fsx

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

// 0.3.10: SHIP reads a spec in a folder that has no git yet. Until the owner's yes nothing
// is written there, so the snapshots of that time go to a private git directory in the SHIP
// store. SHIP's git runners add GitEnv to every call; it is empty as soon as the folder (or
// one above it) has a .git of its own.

var noGit sync.Map // folder -> private git directory

// UseNoGit makes SHIP's git calls in root use gitDir while root has no .git.
func UseNoGit(root, gitDir string) { noGit.Store(root, gitDir) }

// DropNoGit ends that.
func DropNoGit(root string) { noGit.Delete(root) }

// GitEnv is what a git call in dir needs in its environment, usually nothing.
func GitEnv(dir string) (env []string) {
	noGit.Range(func(k, v any) bool {
		root := k.(string)
		if dir != root && !strings.HasPrefix(dir, root+string(filepath.Separator)) || HasGit(dir) {
			return true
		}
		env = []string{"GIT_DIR=" + v.(string), "GIT_WORK_TREE=" + root}
		return false
	})
	return env
}

// HasGit reports whether dir belongs to a git repository: a .git in it or in a folder above
// it that git accepts. git walks past an empty .git folder, and so does this. What is left
// of a damaged repository in dir itself still counts, so that nobody starts a new one over
// it and git's own error is what the owner reads.
func HasGit(dir string) bool {
	own := dir
	for {
		if g := filepath.Join(dir, ".git"); isGit(g) || dir == own && !hollowGit(g) {
			return true
		}
		up := filepath.Dir(dir)
		if up == dir {
			return false
		}
		dir = up
	}
}

func isGit(g string) bool {
	if _, err := os.Lstat(g); err != nil {
		return false
	}
	return exec.Command("git", "--git-dir="+g, "rev-parse", "--git-dir").Run() == nil
}

// hollowGit: there is no .git, or it is a folder without anything of a repository in it.
func hollowGit(g string) bool {
	fi, err := os.Stat(g)
	if err != nil {
		_, lerr := os.Lstat(g)
		return lerr != nil
	}
	if !fi.IsDir() {
		return false
	}
	for _, n := range []string{"HEAD", "objects", "refs", "packed-refs", "config"} {
		if _, err := os.Lstat(filepath.Join(g, n)); err == nil {
			return false
		}
	}
	return true
}
