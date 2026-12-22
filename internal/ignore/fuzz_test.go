package ignore

import "testing"

func FuzzIgnoreMatchAndTraversal(f *testing.F) {
	f.Add("src/**/*.go", "src/a/b/c.go")
	f.Add("node_modules", "../../etc/passwd")
	f.Add("**/*.tmp", "dir/sub/file.tmp")
	f.Add("**/a/**/b", "x/a/y/z/b")
	f.Add("[invalid-glob", "src/main.go")
	f.Add("foo\x00bar", "./foo/../../bar")

	f.Fuzz(func(t *testing.T, pattern, relPath string) {
		// Cap length during fuzzing so pathological quadratic/exponential inputs remain bounded.
		if len(pattern) > 64 {
			pattern = pattern[:64]
		}
		if len(relPath) > 128 {
			relPath = relPath[:128]
		}
		m := New(pattern)
		_ = m.IsExcluded(relPath, false)
		_ = m.IsExcluded(relPath, true)
		_ = MatchPathGlob(pattern, relPath)
	})
}
