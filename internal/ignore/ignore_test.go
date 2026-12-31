package ignore

import "testing"

func TestIsExcludedDirectParity(t *testing.T) {
	cases := []struct {
		name     string
		patterns []string
		rel      string
		isDir    bool
		want     bool
	}{
		{"default_dir", DefaultPatterns, "node_modules", true, true},
		{"default_nested_path", DefaultPatterns, ".git/objects", true, true},
		{"default_glob", DefaultPatterns, "src/cache.tmp", false, true},
		{"default_allow", DefaultPatterns, "src/pkg01/file_00001.go", false, false},
		{"dir_only_dir", []string{"logs/"}, "logs", true, true},
		{"dir_only_file", []string{"logs/"}, "logs", false, false},
		{"anchored_path", []string{"/dist"}, "dist", true, true},
		{"negate_override", []string{"*.tmp", "!important.tmp"}, "important.tmp", false, false},
		{"negate_other", []string{"*.tmp", "!important.tmp"}, "scratch.tmp", false, true},
		{"empty_rel", DefaultPatterns, "", true, false},
		{"dot_rel", DefaultPatterns, ".", true, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := New(tc.patterns...)
			gotDirect := m.IsExcludedDirect(tc.rel, tc.isDir)
			gotFull := m.IsExcluded(tc.rel, tc.isDir)
			if gotDirect != tc.want || gotFull != tc.want {
				t.Fatalf("%s (%q, dir=%v): direct=%v full=%v want=%v", tc.name, tc.rel, tc.isDir, gotDirect, gotFull, tc.want)
			}
		})
	}
}
