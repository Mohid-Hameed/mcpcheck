package client

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func noiseMessage(t *testing.T, noise string) string {
	t.Helper()
	session := serveInit(t, noise, validInit, "")
	finding := findingFor(session, "stdout-noise")
	if finding == nil {
		t.Fatalf("no stdout-noise finding for %.40q in %+v", noise, session.Findings)
	}
	return finding.Message
}

func TestStdoutNoiseTruncatesFourByteCharactersAt80(t *testing.T) {
	got := noiseMessage(t, strings.Repeat("😀", 100)+"\n")
	want := fmt.Sprintf("server wrote non-JSON to stdout: %q", strings.Repeat("😀", 80))
	if got != want {
		t.Errorf("message = %q, want %q", got, want)
	}
}

func TestStdoutNoiseTruncationBoundary(t *testing.T) {
	exact := strings.Repeat("x", 80)
	want := fmt.Sprintf("server wrote non-JSON to stdout: %q", exact)
	if got := noiseMessage(t, exact+"\n"); got != want {
		t.Errorf("80 chars: message = %q, want %q", got, want)
	}
	if got := noiseMessage(t, exact+"y\n"); got != want {
		t.Errorf("81 chars: message = %q, want %q", got, want)
	}
}

func TestStdoutNoiseWithCRLFAndHugeLine(t *testing.T) {
	if got, want := noiseMessage(t, "banner\r\n"), `server wrote non-JSON to stdout: "banner"`; got != want {
		t.Errorf("CRLF: message = %q, want %q", got, want)
	}
	huge := strings.Repeat("z", 1<<20)
	want := fmt.Sprintf("server wrote non-JSON to stdout: %q", huge[:80])
	if got := noiseMessage(t, huge+"\n"); got != want {
		t.Errorf("1MiB line: message length %d, want %d", len(got), len(want))
	}
}

func TestBlankLinesAreNotStdoutNoise(t *testing.T) {
	session := serveInit(t, "\n   \n\t\n", validInit, "\n")
	if len(session.Findings) != 0 {
		t.Errorf("findings = %+v, want none", session.Findings)
	}
}

func TestManyNoiseLinesGiveOneFindingShowingTheFirst(t *testing.T) {
	var noise strings.Builder
	for i := 0; i < 500; i++ {
		fmt.Fprintf(&noise, "line %d\n", i)
	}
	session := serveInit(t, noise.String(), validInit, "")
	count := 0
	for _, finding := range session.Findings {
		if finding.Rule == "stdout-noise" {
			count++
			if !strings.Contains(finding.Message, `"line 0"`) {
				t.Errorf("message = %q", finding.Message)
			}
		}
	}
	if count != 1 {
		t.Errorf("stdout-noise findings = %d, want 1", count)
	}
}

func TestResponseIDsOutsideSentRangeAreMismatches(t *testing.T) {
	for _, id := range []string{"0", "-1", "3", "99999999999999999999", "true"} {
		stray := fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{}}`, id) + "\n"
		session := serveInit(t, stray, validInit, "")
		if findingFor(session, "id-mismatch") == nil {
			t.Errorf("id %s: findings = %+v", id, session.Findings)
		}
	}
}

func TestCursorsWithUnusualCharactersRoundTrip(t *testing.T) {
	cursors := []string{"page two", "ключ/🔑", `quo"te\back`, strings.Repeat("c", 100000)}
	var seen []string
	conn := serveTools(t, func(cursor string) string {
		if cursor != "" {
			seen = append(seen, cursor)
		}
		next := len(seen)
		if next < len(cursors) {
			return fmt.Sprintf(`{"tools":[{"name":"t%d"}],"nextCursor":%q}`, next, cursors[next])
		}
		return `{"tools":[{"name":"last"}]}`
	})
	session, err := Run(context.Background(), conn, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(seen, "\x00") != strings.Join(cursors, "\x00") {
		t.Errorf("cursors echoed back differ from those sent")
	}
	if len(session.Tools) != len(cursors)+1 || len(session.Findings) != 0 {
		t.Errorf("tools = %d, findings = %+v", len(session.Tools), session.Findings)
	}
}

func TestFiftyPagesIsWithinTheCapAndDuplicatesKeepOrder(t *testing.T) {
	pages := 0
	conn := serveTools(t, func(string) string {
		pages++
		if pages == maxToolPages {
			return `{"tools":[{"name":"dup"}]}`
		}
		return fmt.Sprintf(`{"tools":[{"name":"dup"}],"nextCursor":"c%d"}`, pages)
	})
	session, err := Run(context.Background(), conn, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if len(session.Tools) != maxToolPages || pages != maxToolPages {
		t.Errorf("tools = %d, pages = %d, want %d each", len(session.Tools), pages, maxToolPages)
	}
}
