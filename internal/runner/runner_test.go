package runner

import "testing"

func TestParseTestEventsDetectsPanic(t *testing.T) {
	lines := []string{
		`{"Action":"run","Package":"example/pkg","Test":"TestFoo"}`,
		`{"Action":"output","Package":"example/pkg","Test":"TestFoo","Output":"panic: boom\n"}`,
	}

	failedTests, pkgFails, _, _, _ := parseTestEvents(lines)
	if len(pkgFails) != 0 {
		t.Fatalf("expected no package failures")
	}
	if len(failedTests) != 1 || failedTests[0] != "example/pkg.TestFoo" {
		t.Fatalf("expected TestFoo to fail, got %v", failedTests)
	}
}

func TestParseTestEventsDetectsFailAction(t *testing.T) {
	lines := []string{
		`{"Action":"fail","Package":"example/pkg","Test":"TestBar"}`,
	}

	failedTests, pkgFails, _, failedCount, _ := parseTestEvents(lines)
	if len(pkgFails) != 0 {
		t.Fatalf("expected no package failures")
	}
	if failedCount != 1 {
		t.Fatalf("expected failed count 1")
	}
	if len(failedTests) != 1 || failedTests[0] != "example/pkg.TestBar" {
		t.Fatalf("expected TestBar to fail, got %v", failedTests)
	}
}

func TestBuildRegex(t *testing.T) {
	regex := buildRegex([]string{"TestOne", "TestTwo"})
	if regex == nil {
		t.Fatalf("expected regex")
	}
	if !regex.MatchString("TestOne") || !regex.MatchString("TestTwo") {
		t.Fatalf("expected regex to match tests")
	}
}
