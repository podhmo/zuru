package main

import "testing"

func TestUnwindPrototypeComparison(t *testing.T) {
	results, err := measureUnwindPrototype()
	if err != nil {
		t.Fatal(err)
	}
	byCase := map[string]unwindCaseResult{}
	for _, result := range results {
		byCase[result.Case] = result
		if !result.UnwindStoppedAtFirstDeps {
			t.Fatalf("%s did not unwind at the first dependency declaration", result.Case)
		}
		if !result.FirstDeclarationArgsKept {
			t.Fatalf("%s did not preserve the first declaration's actual args", result.Case)
		}
		if !result.UnwindDroppedRuntimeEdges {
			t.Fatalf("%s did not drop a runtime edge", result.Case)
		}
	}

	repeated := byCase["repeated-leading-declarations"]
	if got := repeated.DroppedEdges[0].Args; len(got) != 2 || got[0] != "second" || got[1] != "2" {
		t.Fatalf("repeated declaration dropped args mismatch: %#v", repeated.DroppedEdges)
	}

	nested := byCase["nested-runtime-dependency"]
	if got := nested.DroppedEdges[0]; got.Parent != "Mid" || got.Dependency != "Setup" {
		t.Fatalf("nested dependency drop mismatch: %#v", nested.DroppedEdges)
	}

	late := byCase["late-effect-then-declaration"]
	if !late.UnwindAvoidedLaterEffects {
		t.Fatalf("late case did not avoid the post-declaration effect: %#v", late)
	}

	generated := byCase["conditional-generated-argument"]
	if got := generated.UnwindEdges[0].Args; len(got) != 2 || got[0] != "generated" || got[1] != "4" {
		t.Fatalf("generated task.F arg mismatch: %#v", generated.UnwindEdges)
	}
}
