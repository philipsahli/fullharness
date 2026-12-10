package main_test

import (
	"reflect"
	"testing"

	stresstests "github.com/philipsahli/fullharness/scripts/stresstests"
)

type span = stresstests.Span

const file = `package x

import "testing"

// TestA has a comment.
func TestA(t *testing.T) {
	a := 1
	_ = a
}

func helper() int {
	return 2
}

func TestB(t *testing.T) {
	_ = helper()
}

func TestMain(m *testing.M) { m.Run() }

func Testify() {}

func (s suite) TestMethod() {}
`

func TestSelectTests(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		changed []span
		whole   bool
		want    []string
	}{
		{name: "nothing changed"},
		{name: "a line inside one test", changed: []span{{From: 7, To: 7}}, want: []string{"TestA"}},
		{name: "the comment above a test", changed: []span{{From: 5, To: 5}}, want: []string{"TestA"}},
		{name: "lines in two tests", changed: []span{{From: 8, To: 8}, {From: 16, To: 16}}, want: []string{"TestA", "TestB"}},
		{name: "a helper selects every test of the file", changed: []span{{From: 12, To: 12}}, want: []string{"TestA", "TestB"}},
		{name: "an import selects every test of the file", changed: []span{{From: 3, To: 3}}, want: []string{"TestA", "TestB"}},
		{name: "TestMain selects every test of the file", changed: []span{{From: 19, To: 19}}, want: []string{"TestA", "TestB"}},
		{name: "a change that runs past a test's end", changed: []span{{From: 8, To: 10}}, want: []string{"TestA", "TestB"}},
		{name: "a new file", whole: true, want: []string{"TestA", "TestB"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, err := stresstests.SelectTests("x_test.go", []byte(file), c.changed, c.whole)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}

func TestHunks(t *testing.T) {
	t.Parallel()
	diff := `diff --git a/x_test.go b/x_test.go
--- a/x_test.go
+++ b/x_test.go
@@ -7 +7 @@ func TestA(t *testing.T) {
-	a := 1
+	a := 2
@@ -12,0 +13,3 @@ func helper() int {
+	// one
+	// two
+	// three
@@ -20,2 +22,0 @@ func TestB(t *testing.T) {
-	gone()
-	gone()
`
	want := []span{{From: 7, To: 7}, {From: 13, To: 15}, {From: 22, To: 22}}
	if got := stresstests.Hunks(diff); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
