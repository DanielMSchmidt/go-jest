package runner

import "testing"

func TestParseTestEventsDetectsPanic(t *testing.T) {
	lines := []string{
		`{"Action":"run","Package":"example/pkg","Test":"TestFoo"}`,
		`{"Action":"output","Package":"example/pkg","Test":"TestFoo","Output":"panic: boom\n"}`,
	}

	failedTests, pkgFails, _, _, _, _ := parseTestEvents(lines)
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

	failedTests, pkgFails, _, failedCount, _, _ := parseTestEvents(lines)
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

func TestParseTestEventsSubtestParentStatus(t *testing.T) {
	lines := []string{
		`{"Action":"run","Package":"example/pkg","Test":"TestParent/SubA"}`,
		`{"Action":"pass","Package":"example/pkg","Test":"TestParent/SubA"}`,
		`{"Action":"run","Package":"example/pkg","Test":"TestParent/SubB"}`,
		`{"Action":"fail","Package":"example/pkg","Test":"TestParent/SubB"}`,
	}

	failedTests, _, passedCount, failedCount, _, _ := parseTestEvents(lines)
	if passedCount == 0 {
		t.Fatalf("expected passed count to include subtest")
	}
	if failedCount == 0 {
		t.Fatalf("expected failed count to include subtest")
	}
	if contains(failedTests, "example/pkg.TestParent") {
		t.Fatalf("did not expect parent marked failing")
	}
}

func contains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
