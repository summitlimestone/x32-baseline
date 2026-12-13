package repo

import (
	"reflect"
	"testing"
)

// The bulk readers must agree with the one-call-per-item versions, checked
// against the real history of the repository the app lives in.
func TestBatchMatchesSingleCalls(t *testing.T) {
	r, err := Open("../../..")
	if err != nil {
		t.Skip("not inside the x32-baseline repo:", err)
	}
	defer r.Close()
	commits, err := r.Log(0)
	if err != nil || len(commits) == 0 {
		t.Fatal("no history", err)
	}
	bulk, err := r.ChangesInCommits(commits)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range commits {
		one, err := r.CommitChanges(c.Parent, c.Hash)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(one, bulk[c.Hash]) {
			t.Errorf("%s: bulk %v, single %v", c.Short, bulk[c.Hash], one)
		}
		for _, f := range one {
			for _, rev := range []string{c.Parent, c.Hash} {
				if rev == "" {
					continue
				}
				want, wantOK := "", false
				if out, err := r.git("show", rev+":"+f.Path); err == nil {
					want, wantOK = out, true
				}
				got, gotOK := r.Show(rev, f.Path)
				if got != want || gotOK != wantOK {
					t.Errorf("%s:%s differs (found %v vs %v, %d vs %d bytes)", rev[:7], f.Path, gotOK, wantOK, len(got), len(want))
				}
			}
		}
	}
	if _, ok := r.Show(commits[0].Hash, "presets"); !ok {
		t.Error("a folder should count as existing")
	}
	if _, ok := r.Show(commits[0].Hash, "no/such/file"); ok {
		t.Error("missing file reported as found")
	}
}
