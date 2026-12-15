package main

import "testing"

// Models wrap sentinels in backticks, quotes or bold markers often enough that
// an exact-match check silently fell back to a chat answer instead of routing
// the job to the workspace.
func TestIsWorkerDispatchAcceptsWrappedMarker(t *testing.T) {
	for _, text := range []string{
		workerDispatch,
		"  " + workerDispatch + "\n",
		"`" + workerDispatch + "`",
		"**" + workerDispatch + "**",
		"\"" + workerDispatch + "\"",
		"_" + workerDispatch + "_",
	} {
		if !isWorkerDispatch(text) {
			t.Errorf("isWorkerDispatch(%q) = false, want true", text)
		}
	}
}

func TestIsWorkerDispatchRejectsExplanations(t *testing.T) {
	for _, text := range []string{
		"",
		"I could dispatch with " + workerDispatch + " if you want.",
		"Sure, checking the specs now.",
		"VECTRA_DISPATCH_SUPERCHARGE_V2",
	} {
		if isWorkerDispatch(text) {
			t.Errorf("isWorkerDispatch(%q) = true, want false", text)
		}
	}
}
