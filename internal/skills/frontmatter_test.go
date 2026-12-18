package skills

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestParseSkillMD(t *testing.T) {
	tests := []struct {
		name     string
		src      string
		wantFM   Frontmatter
		wantBody string
		wantErr  string
	}{
		{
			name:     "name description and body",
			src:      "---\nname: demo\ndescription: Does a thing. Use when asked.\n---\n# Demo\ntext\n",
			wantFM:   Frontmatter{Name: "demo", Description: "Does a thing. Use when asked."},
			wantBody: "# Demo\ntext\n",
		},
		{
			name:     "windows line endings",
			src:      "---\r\nname: demo\r\ndescription: d\r\n---\r\nbody\r\n",
			wantFM:   Frontmatter{Name: "demo", Description: "d"},
			wantBody: "body\r\n",
		},
		{
			name:     "empty body",
			src:      "---\nname: demo\n---\n",
			wantFM:   Frontmatter{Name: "demo"},
			wantBody: "",
		},
		{name: "no frontmatter", src: "# just a heading\n", wantErr: "must start with"},
		{name: "unterminated", src: "---\nname: demo\n", wantErr: "not closed"},
		{name: "bad yaml", src: "---\nname: [oops\n---\nbody", wantErr: "frontmatter is not valid YAML"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fm, body, err := ParseSkillMD([]byte(tt.src))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(tt.wantFM, fm); diff != "" {
				t.Errorf("frontmatter (-want +got):\n%s", diff)
			}
			if body != tt.wantBody {
				t.Errorf("body = %q, want %q", body, tt.wantBody)
			}
		})
	}
}
