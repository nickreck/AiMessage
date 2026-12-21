package redact

import (
	"strings"
	"testing"
)

func TestTextReplacesEverySecretKind(t *testing.T) {
	cases := []struct {
		name, in, secret, kind string
	}{
		{"github classic token", "push with ghp_" + strings.Repeat("a1B2", 9) + " now", "a1B2a1B2a1B2", "github_token"},
		{"github oauth token", "gho_" + strings.Repeat("Z9y8", 10), "Z9y8Z9y8", "github_token"},
		{"github app user token", "token ghu_" + strings.Repeat("x", 36), strings.Repeat("x", 36), "github_token"},
		{"github fine-grained token", "github_pat_" + strings.Repeat("11AB_cd", 7), "11AB_cd11AB_cd", "github_token"},
		{"aws access key", "AWS_ACCESS_KEY_ID AKIAIOSFODNN7EXAMPLE", "AKIAIOSFODNN7EXAMPLE", "aws_key"},
		{"aws session key", "ASIAY34FZKBOKMUTVV7A in use", "ASIAY34FZKBOKMUTVV7A", "aws_key"},
		{"bearer header", "Authorization: Bearer abcdef0123456789abcdef", "abcdef0123456789abcdef", "bearer"},
		{"bearer header lower case", "authorization: bearer gho.ABCdef0123456789+/==", "ABCdef0123456789", "bearer"},
		{"rsa private key", "-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA\nline2\n-----END RSA PRIVATE KEY-----", "MIIEowIBAAKCAQEA", "private_key"},
		{"openssh private key", "key:\n-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXk\n-----END OPENSSH PRIVATE KEY-----\n", "b3BlbnNzaC1rZXk", "private_key"},
		{"slack token", "xoxb-123456789012-abcdefghij", "123456789012-abcdefghij", "slack_token"},
		{"api key", "sk-ant-api03-abcdefghijklmnopqrstuvwxyz", "abcdefghijklmnopqrstuvwxyz", "api_key"},
		{"google key", "AIzaSyA-1234567890abcdefghijklmnopqrstu", "1234567890abcdefghijklmnopqrstu", "google_key"},
		{"jwt", "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dBjftJeZ4CVPmB92K27uhbUJU1p1r_wW1gFWFOEjXk", "dBjftJeZ4CVPmB92", "jwt"},
		{"url password", "postgres://admin:s3cretpw@db.internal/app", "s3cretpw", "url_password"},
		{"assignment", `password: "hunter2hunter2"`, "hunter2hunter2", "assignment"},
		{"email", "mail me at jane.doe@example.co.uk please", "jane.doe@example", "email"},
		{"phone", "call (555) 123-4567 today", "123-4567", "phone"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, counts := Counted(c.in)
			if strings.Contains(out, c.secret) || !strings.Contains(out, "REDACTED") {
				t.Fatalf("not redacted: %q -> %q", c.in, out)
			}
			if counts[c.kind] == 0 {
				t.Fatalf("counts %v have no %s", counts, c.kind)
			}
			if Text(c.in) != out {
				t.Fatalf("Text and Counted differ: %q, %q", Text(c.in), out)
			}
		})
	}
}

func TestTextKeepsWhatIsNoSecret(t *testing.T) {
	for _, keep := range []string{
		"meeting at 10:30:45 about the 2024-05-01 release",
		"the token ring network",
		"version 1.2.3 build 4567",
		"a bearer of bad news",
		"ghp_short",
		"git push origin master",
	} {
		if out, counts := Counted(keep); out != keep || len(counts) != 0 {
			t.Errorf("over-redacted: %q -> %q %v", keep, out, counts)
		}
	}
}

func TestCountedCountsEachMatch(t *testing.T) {
	out, counts := Counted("AKIAIOSFODNN7EXAMPLE and AKIAI44QH8DHBEXAMPLE, a@b.io")
	if counts["aws_key"] != 2 || counts["email"] != 1 {
		t.Fatalf("counts %v of %q", counts, out)
	}
	if strings.Count(out, "[REDACTED:aws_key]") != 2 {
		t.Fatalf("%q", out)
	}
}
