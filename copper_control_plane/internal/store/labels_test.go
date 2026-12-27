package store

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseLabelList(t *testing.T) {
	got, err := ParseLabelList("prod, GPU; rack-1\nrack-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0] != "prod" || got[1] != "GPU" || got[2] != "rack-1" {
		t.Fatalf("got %#v", got)
	}
	empty, err := ParseLabelList("  , ; \n ")
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty: %#v err=%v", empty, err)
	}
}

func TestAddInstalledLabelToManyServers(t *testing.T) {
	// Regression: ensureLabelID must not reuse a stale LastInsertId when the
	// "installed" row already exists — otherwise only the first host is tagged.
	dir := t.TempDir()
	st, err := Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	var ids []int64
	for i := 1; i <= 3; i++ {
		id, err := st.CreateServer(Server{
			Name: fmt.Sprintf("n%d", i), Username: "u", Password: "p",
			Endpoint: fmt.Sprintf("https://10.0.0.%d", i),
		})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	// Simulate other autoincrement activity between label attaches.
	_, _ = st.CreateServer(Server{
		Name: "noise", Username: "u", Password: "p", MAC: "aa:bb:cc:dd:ee:ff",
	})

	for _, id := range ids {
		if err := st.AddServerLabels(id, []string{LabelInstalled}); err != nil {
			t.Fatalf("server %d: %v", id, err)
		}
	}
	for _, id := range ids {
		srv, err := st.GetServer(id)
		if err != nil {
			t.Fatal(err)
		}
		if !ServerHasAllLabels(*srv, []string{LabelInstalled}) {
			t.Fatalf("server %d labels=%v want installed", id, srv.Labels)
		}
	}
}

func TestServerLabelsCRUD(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	id, err := st.CreateServer(Server{
		Name: "n1", Username: "u", Password: "p", Endpoint: "https://10.0.0.1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetServerLabels(id, []string{"prod", "gpu", "prod"}); err != nil {
		t.Fatal(err)
	}
	srv, err := st.GetServer(id)
	if err != nil {
		t.Fatal(err)
	}
	if len(srv.Labels) != 2 {
		t.Fatalf("labels=%v", srv.Labels)
	}
	if err := st.AddServerLabels(id, []string{"rack-a", "GPU"}); err != nil {
		t.Fatal(err)
	}
	srv, _ = st.GetServer(id)
	if len(srv.Labels) != 3 {
		t.Fatalf("after add labels=%v", srv.Labels)
	}
	if err := st.RemoveServerLabels(id, []string{"gpu"}); err != nil {
		t.Fatal(err)
	}
	srv, _ = st.GetServer(id)
	for _, l := range srv.Labels {
		if strings.EqualFold(l, "gpu") {
			t.Fatalf("gpu still present: %v", srv.Labels)
		}
	}
	id2, err := st.CreateServer(Server{
		Name: "n2", Username: "u", Password: "p", MAC: "aa:bb:cc:dd:ee:02",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddLabelsToServers([]int64{id, id2}, []string{"batch"}); err != nil {
		t.Fatal(err)
	}
	list, err := st.ListServers()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("list len %d", len(list))
	}
	for _, s := range list {
		if !ServerHasAllLabels(s, []string{"batch"}) {
			t.Fatalf("server %s missing batch: %v", s.Name, s.Labels)
		}
	}
	all, err := st.ListLabels()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) < 3 {
		t.Fatalf("catalog=%v", all)
	}
}

func TestDeleteLabelRemovesFromCatalogAndAllServers(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	s1, err := st.CreateServer(Server{Name: "n1", Username: "u", Password: "p", Endpoint: "https://10.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	s2, err := st.CreateServer(Server{Name: "n2", Username: "u", Password: "p", Endpoint: "https://10.0.0.2"})
	if err != nil {
		t.Fatal(err)
	}
	s3, err := st.CreateServer(Server{Name: "n3", Username: "u", Password: "p", Endpoint: "https://10.0.0.3"})
	if err != nil {
		t.Fatal(err)
	}

	if err := st.SetServerLabels(s1, []string{"test", "prod"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetServerLabels(s2, []string{"test", "prod"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetServerLabels(s3, []string{"prod"}); err != nil {
		t.Fatal(err)
	}

	// Case-insensitive delete removes label from catalog AND both servers carrying it.
	removed, deleted, err := st.DeleteLabel("TEST")
	if err != nil {
		t.Fatalf("DeleteLabel: %v", err)
	}
	if !deleted || removed != 2 {
		t.Fatalf("DeleteLabel got deleted=%v removed=%d, want true, 2", deleted, removed)
	}

	all, err := st.ListLabels()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || all[0] != "prod" {
		t.Fatalf("catalog after delete = %v, want [prod]", all)
	}

	list, err := st.ListServers()
	if err != nil {
		t.Fatal(err)
	}
	for _, srv := range list {
		if ServerHasAllLabels(srv, []string{"test"}) {
			t.Fatalf("server %s still has deleted label test: %v", srv.Name, srv.Labels)
		}
		if !ServerHasAllLabels(srv, []string{"prod"}) {
			t.Fatalf("server %s lost unrelated label prod: %v", srv.Name, srv.Labels)
		}
	}

	// Second delete reports not found (deleted=false, err=nil).
	removed2, deleted2, err := st.DeleteLabel("test")
	if err != nil || deleted2 || removed2 != 0 {
		t.Fatalf("second DeleteLabel got (%d, %v, %v), want (0, false, nil)", removed2, deleted2, err)
	}

	// Empty label rejected.
	if _, _, err := st.DeleteLabel("   "); err == nil {
		t.Fatal("expected error for empty label name")
	}
}
