package zenith

import "testing"

// Loading the model costs ~40 MB of native memory and hundreds of
// milliseconds, and the memory is never returned. Every database in a process
// must therefore share one session per model, or a server that opens a
// database per request grows without bound.
func TestSharedLocalEmbedder_IsReusedAcrossOpens(t *testing.T) {
	a, err := sharedLocalEmbedder("", "")
	if err != nil {
		t.Skip("no bundled model in this build:", err)
	}
	b, err := sharedLocalEmbedder("", "")
	if err != nil {
		t.Fatal(err)
	}
	if a != b {
		t.Fatal("a second open created a second model session")
	}
}

func TestOpenCloseCycles_DoNotCreateNewModelSessions(t *testing.T) {
	first, err := sharedLocalEmbedder("", "")
	if err != nil {
		t.Skip("no bundled model in this build:", err)
	}
	for i := 0; i < 5; i++ {
		db, err := Open(":memory:")
		if err != nil {
			t.Fatal(err)
		}
		db.Close()
	}
	again, _ := sharedLocalEmbedder("", "")
	if first != again {
		t.Fatal("open/close cycles replaced the shared model session")
	}
	if n := sharedEmbedderCount(); n != 1 {
		t.Fatalf("%d model sessions exist after repeated opens, want 1", n)
	}
}
