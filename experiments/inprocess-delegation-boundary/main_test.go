package main

import "testing"

func TestTaskSucceededRequiresStatusInSameBuildEvent(t *testing.T) {
	output := []byte(`{"type":"task.end","task":"Other","data":{"status":"ok"}}
{"type":"task.end","task":"Build","data":{"status":"error"}}
`)
	succeeded, err := taskSucceeded(output, "Build")
	if err != nil {
		t.Fatal(err)
	}
	if succeeded {
		t.Fatal("failed Build was treated as succeeded because another event was ok")
	}
}

func TestTaskSucceededFindsSuccessfulBuildEvent(t *testing.T) {
	output := []byte(`{"type":"task.end","task":"Build","data":{"status":"ok"}}
`)
	succeeded, err := taskSucceeded(output, "Build")
	if err != nil {
		t.Fatal(err)
	}
	if !succeeded {
		t.Fatal("successful Build was not detected")
	}
}
