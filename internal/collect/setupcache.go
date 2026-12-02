package collect

import (
	"strconv"
	"strings"
)

// Dependency caches of setup actions. actions/setup-go (cache on by
// default since v4), actions/setup-node, actions/setup-python and
// actions/setup-java (cache: <package manager>) restore a cache in their
// main step and save it in their post step when the key missed, through the
// same cache service as actions/cache: the same branch scopes, cache-mode
// and read-only default apply. gop models each as a CacheStep that both
// restores and saves, with a key built like the action's and the paths
// it caches, so two steps of the same setup (tool, package manager,
// dependency files, version) match by expression (inferred evidence), and
// steps of different setups do not.
//
// Key formats, from each action's source:
//
//   - setup-go: setup-go-<os>-<arch>-go-<version>-<hash of cache-dependency-path, default go.sum>
//   - setup-node: node-cache-<os>-<arch>-<manager>-<hash of cache-dependency-path, default the lock file>
//   - setup-python: setup-python-<os>-<arch>-python-<version>-<manager>-<hash of cache-dependency-path>
//   - setup-java: setup-java-<os>-<arch>-<manager>-<hash of cache-dependency-path, default the build files>
//
// None of them passes restore-keys. A setup action gop does not model that
// is asked to cache (or caches by default) is a CacheGap: not modelled,
// not "no cache".

// CacheGap is a setup action step whose cache gop does not model.
type CacheGap struct {
	Job    string
	Action string // owner/repo[/path] as written
	Line   int    // 1-based line of the step's uses: key
}

// setupPaths are the directories each setup cache saves, as the action
// computes them at run time; they stand in for the cache version.
var setupPaths = map[string][]string{
	"go":            {"$(go env GOMODCACHE)", "$(go env GOCACHE)"},
	"node/npm":      {"$(npm config get cache)"},
	"node/yarn":     {"$(yarn cache dir)"},
	"node/pnpm":     {"$(pnpm store path)"},
	"python/pip":    {"$(pip cache dir)"},
	"python/pipenv": {"~/.local/share/virtualenvs"},
	"python/poetry": {"$(poetry config cache-dir)", "$(poetry config virtualenvs.path)"},
	"java/maven":    {"~/.m2/repository"},
	"java/gradle":   {"~/.gradle/caches", "~/.gradle/wrapper"},
	"java/sbt":      {"~/.ivy2/cache", "~/.sbt", "~/.cache/coursier"},
}

// setupDeps are the default dependency files each setup cache hashes.
var setupDeps = map[string]string{
	"go":            "go.sum",
	"node/npm":      "package-lock.json, npm-shrinkwrap.json, yarn.lock",
	"node/yarn":     "yarn.lock",
	"node/pnpm":     "pnpm-lock.yaml",
	"python/pip":    "**/requirements.txt",
	"python/pipenv": "**/Pipfile.lock",
	"python/poetry": "**/poetry.lock",
	"java/maven":    "**/pom.xml",
	"java/gradle":   "**/*.gradle*, **/gradle-wrapper.properties",
	"java/sbt":      "**/*.sbt, **/project/build.properties",
}

// setupCache models the cache of one setup action step: a CacheStep when
// gop models it and the step caches, a gap (the action's name) when the
// step may cache through an action gop does not model, neither otherwise.
func setupCache(w *yamlWalk, u ActionUse, with *yamlMap) (*CacheStep, string) {
	in := func(k string) string { return strings.TrimSpace(scalarOf(w, field(with, k))) }
	name := strings.ToLower(u.Owner + "/" + u.Repo)
	if u.Path != "" {
		name += "/" + strings.ToLower(strings.Trim(u.Path, "/"))
	}
	major := refMajor(u.Ref)
	var tool, manager, version string
	switch name {
	case "actions/setup-go":
		switch c := in("cache"); {
		case isFalse(c):
			return nil, ""
		case c == "" && major >= 0 && major < 4:
			return nil, "" // off by default before v4
		}
		tool, version = "go", firstSet(in("go-version"), fileVersion(in("go-version-file")))
	case "actions/setup-node":
		manager = strings.ToLower(in("cache"))
		if manager == "" {
			// v5 caches npm when package.json names a package manager,
			// which gop does not read.
			if (major < 0 || major >= 5) && !isFalse(in("package-manager-cache")) {
				return nil, name
			}
			return nil, ""
		}
		tool = "node"
	case "actions/setup-python":
		manager = strings.ToLower(in("cache"))
		if manager == "" {
			return nil, ""
		}
		tool, version = "python", firstSet(in("python-version"), fileVersion(in("python-version-file")))
	case "actions/setup-java":
		manager = strings.ToLower(in("cache"))
		if manager == "" {
			return nil, ""
		}
		tool = "java"
	default:
		if unmodelledCache(name, with, in) {
			return nil, name
		}
		return nil, ""
	}
	id := tool
	if manager != "" {
		id += "/" + manager
	}
	paths, ok := setupPaths[id]
	if !ok {
		if strings.Contains(manager, "${{") {
			// the manager is chosen at run time: the paths are unknown
			paths = []string{"$(" + tool + " cache: " + manager + ")"}
		} else {
			return nil, name // a manager gop does not know
		}
	}
	deps := setupDeps[id]
	if d := lines(in("cache-dependency-path")); len(d) > 0 {
		deps = strings.Join(d, ", ")
	}
	if deps == "" {
		deps = "?"
	}
	key := "${{ runner.os }}-${{ runner.arch }}-"
	switch tool {
	case "go":
		key = "setup-go-" + key + "go-" + version
	case "node":
		key = "node-cache-" + key + manager
	case "python":
		key = "setup-python-" + key + "python-" + version + "-" + manager
	case "java":
		key = "setup-java-" + key + manager
	}
	key += "-${{ hashFiles('" + deps + "') }}"
	return &CacheStep{Via: name, Save: true, Restore: true, Key: key, Paths: append([]string(nil), paths...)}, ""
}

// unmodelledCache reports whether a setup action gop does not model may
// cache: a setup-* action with a cache input that is not false, or one
// that caches by default.
func unmodelledCache(name string, with *yamlMap, in func(string) string) bool {
	switch name {
	case "gradle/actions/setup-gradle", "gradle/gradle-build-action":
		return !strings.EqualFold(in("cache-disabled"), "true") // caches by default
	}
	last := name[strings.LastIndex(name, "/")+1:]
	if !strings.HasPrefix(last, "setup-") || with == nil {
		return false
	}
	for _, k := range with.keys {
		if !strings.Contains(strings.ToLower(k), "cache") || strings.Contains(strings.ToLower(k), "disable") {
			continue
		}
		if v := in(k); v != "" && !isFalse(v) {
			return true
		}
	}
	return false
}

// isFalse reports whether an action input is the boolean false.
func isFalse(v string) bool { return strings.EqualFold(strings.TrimSpace(v), "false") }

// firstSet returns the first non-empty value.
func firstSet(vs ...string) string {
	for _, v := range vs {
		if v != "" {
			return v
		}
	}
	return ""
}

// fileVersion names a version read from a file, so two steps reading the
// same file share a key.
func fileVersion(file string) string {
	if file == "" {
		return ""
	}
	return "file:" + file
}

// refMajor is the major version of a tag ref (v4, v4.1.0, 4), or -1 when
// the ref is a SHA, a branch or otherwise unknown.
func refMajor(ref string) int {
	r := strings.TrimPrefix(strings.ToLower(ref), "v")
	if i := strings.IndexByte(r, '.'); i >= 0 {
		r = r[:i]
	}
	if r == "" || len(r) > 3 {
		return -1
	}
	n, err := strconv.Atoi(r)
	if err != nil {
		return -1
	}
	return n
}
