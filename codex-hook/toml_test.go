package main

import (
	"slices"
	"strings"
	"testing"
)

func TestPushRemovesStateOnlySection(t *testing.T) {
	src, err := parseTOML("model_verbosity = 'high'\n\n[tui]\nscreen_reader_detection_done = true\nrecap_2026_seen = true\n\n[empty]\n")
	if err != nil {
		t.Fatal(err)
	}
	dst, err := parseTOML("model_verbosity = 'low'\n\n[tui]\nstatus_line = ['model']\n\n[empty]\n")
	if err != nil {
		t.Fatal(err)
	}
	want := "model_verbosity = 'high'\n\n[empty]\n"
	if got := mergeTOML(src, dst, false); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestPushStateOnlyParentWithSharedChild(t *testing.T) {
	src, err := parseTOML("[tui]\nrecap_2026_seen = true\n\n[tui.custom]\ncolor = 'blue'\n")
	if err != nil {
		t.Fatal(err)
	}
	dst, err := parseTOML("[tui]\ncustom.color = 'old'\n")
	if err != nil {
		t.Fatal(err)
	}
	got := mergeTOML(src, dst, false)
	if strings.Contains(got, "[tui]\n") || !strings.Contains(got, "[tui.custom]\ncolor = 'blue'\n") {
		t.Fatal(got)
	}
}

func TestPushRemovesSectionSeparators(t *testing.T) {
	local := "model_verbosity = 'high' # local\n\n[other]\nkey = true\n"
	tracked := "model_verbosity = 'low' # keep\n\n[projects.'path']\ntrust_level = 'trusted'\n\n# other settings\n[other] # header\nkey = false # end\n\n[hooks.state]\nkey = 'old'\n\n[hooks.state.'nested']\nkey = 'old'\n\n\n"
	want := "model_verbosity = 'high' # keep\n\n# other settings\n[other] # header\nkey = true # end\n"
	for _, newline := range []string{"\n", "\r\n"} {
		t.Run(strings.ReplaceAll(newline, "\r", "CR"), func(t *testing.T) {
			src, err := parseTOML(strings.ReplaceAll(local, "\n", newline))
			if err != nil {
				t.Fatal(err)
			}
			dst, err := parseTOML(strings.ReplaceAll(tracked, "\n", newline))
			if err != nil {
				t.Fatal(err)
			}
			if got, expected := mergeTOML(src, dst, false), strings.ReplaceAll(want, "\n", newline); got != expected {
				t.Fatalf("got %q, want %q", got, expected)
			}
		})
	}
}

func TestFormatKey(t *testing.T) {
	path := []string{"tui", "status_line_use_colors", "a-b_2", "", "a.b", "a b", `a\b`, "한글"}
	want := `tui.status_line_use_colors.a-b_2.""."a.b"."a b"."a\\b"."한글"`
	formatted := formatKey(path)
	if formatted != want {
		t.Fatalf("got %q, want %q", formatted, want)
	}
	parsed, _, err := scanKey(formatted+"=", 0, '=')
	if err != nil || !slices.Equal(parsed, path) {
		t.Fatalf("key round trip failed: %v, %v", parsed, err)
	}
}

func TestRejectInvalidStatements(t *testing.T) {
	for _, input := range []string{
		`"""key""" = 1`, `'''key''' = 1`, `["""tui"""]`, `[[a.'''key''']]`,
		`[tui] garbage`, `[[table]] garbage`, `model = "gpt" garbage`, `model = 'gpt' garbage`,
		`model = true garbage`, `model = 123 garbage`, `model = [1, 2] garbage`, `model = {a=1} garbage`,
		"model = \"\"\"a\nb\"\"\" garbage", "model = '''a\nb''' garbage",
		`model = 1979-05-27 07:32:00Z garbage`,
	} {
		t.Run(input, func(t *testing.T) {
			if _, err := parseTOML(input); err == nil {
				t.Fatalf("accepted invalid statement %q", input)
			}
		})
	}
}

func TestStatementTrailingComments(t *testing.T) {
	for _, input := range []string{
		"[tui]  # table\r\n", "[[table]]\t# array\n", `"" = 1 # empty key`,
		`model = "gpt" # string`, `model = 'gpt' # literal`, `model = true # bool`,
		"value = 123 \r\n", "value = [1,\n # comment\n2] # array", `value = {a=1} # map`,
		"value = \"\"\"a\nb\"\"\" # multiline", "value = '''a\nb''' # literal multiline",
		`value = 1979-05-27 07:32:00Z # offset date-time`,
		`value = 1979-05-27 07:32:00.123 # local date-time`,
		`value = 1979-05-27T07:32:00Z # date-time`,
		`value = 1979-05-27 # date`, `value = 07:32:00 # time`,
	} {
		t.Run(input, func(t *testing.T) {
			if _, err := parseTOML(input); err != nil {
				t.Fatalf("rejected valid statement %q: %v", input, err)
			}
		})
	}
}

func TestPullPreservesSectionSeparators(t *testing.T) {
	for _, tc := range []struct {
		name, local, tracked, want string
	}{
		{
			name:    "existing section",
			local:   "[tui]\nrecap_2026_seen = true\n\n[tui.model_availability_nux]\nmodel = true\n",
			tracked: "[tui]\nstatus_line = ['model']\nstatus_line_use_colors = true\n",
			want:    "[tui]\nrecap_2026_seen = true\nstatus_line = ['model']\nstatus_line_use_colors = true\n\n[tui.model_availability_nux]\nmodel = true\n",
		},
		{
			name:    "empty root",
			local:   "[projects.'path']\ntrust_level = 'trusted'\n",
			tracked: "model = 'gpt'\nmodel_reasoning_effort = 'high'\nmodel_verbosity = 'high'\napproval_policy = 'on-request'\n",
			want:    "model_verbosity = 'high'\napproval_policy = 'on-request'\n\n[projects.'path']\ntrust_level = 'trusted'\n",
		},
		{
			name:    "next section comment",
			local:   "[tui]\nrecap_2026_seen = true\n\n# other settings\n[other]\nkey = true\n",
			tracked: "[tui]\nstatus_line = ['model']\n",
			want:    "[tui]\nrecap_2026_seen = true\nstatus_line = ['model']\n\n# other settings\n[other]\nkey = true\n",
		},
		{
			name:    "empty root with existing separator and BOM",
			local:   "\ufeff\n[projects.'path']\ntrust_level = 'trusted'\n",
			tracked: "model_verbosity = 'high'\n",
			want:    "\ufeffmodel_verbosity = 'high'\n\n[projects.'path']\ntrust_level = 'trusted'\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, newline := range []string{"\n", "\r\n"} {
				src, err := parseTOML(strings.ReplaceAll(tc.tracked, "\n", newline))
				if err != nil {
					t.Fatal(err)
				}
				dst, err := parseTOML(strings.ReplaceAll(tc.local, "\n", newline))
				if err != nil {
					t.Fatal(err)
				}
				if got, want := mergeTOML(src, dst, true), strings.ReplaceAll(tc.want, "\n", newline); got != want {
					t.Fatalf("got %q, want %q", got, want)
				}
			}
		})
	}
}
