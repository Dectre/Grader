package api

import (
	"fmt"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
)

func TestIsolatedAssignmentsAndStaleWrite(t *testing.T) {
	s := fixture(t)
	if err := os.CopyFS("Assignments/HW10", os.DirFS("Assignments/HW9")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"HW9", "HW10"} {
		if w := post(s, "/api/select", fmt.Sprintf(`{"name":%q}`, name)); w.Code != 200 {
			t.Fatal(w.Body)
		}
	}
	if w := post(s, "/api/student/0003/submit", initialGrade); w.Code < 400 {
		t.Fatal("unscoped write accepted")
	}
	if w := post(s, gradePath, initialGrade); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w := post(s, "/api/v1/assignments/HW10/student/0003/submit", `{"grades":{"Q1":7}}`); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if s.sessions["HW9"].dm.Students[0].TotalScore != 15 || s.sessions["HW10"].dm.Students[0].TotalScore != 7 {
		t.Fatal("grades crossed assignments")
	}
	if w := request(s, "POST", gradePath, initialGrade, "stale"); w.Code != 409 {
		t.Fatal("stale revision accepted", w.Code)
	}
	var wg sync.WaitGroup
	for i := range 5 {
		wg.Go(func() {
			for _, path := range []string{"/api/v1/assignments/HW9/init", "/api/assignments", "/api/v1/assignments/HW10/download/grades"} {
				w := httptest.NewRecorder()
				s.router.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
				if w.Code != 200 {
					t.Errorf("%s %d", path, w.Code)
				}
			}
			if w := request(s, "POST", "/api/v1/assignments/HW9/student/0003/flag", `{"flagged":true}`, "stale"); w.Code != 409 {
				t.Errorf("flag %d %d", i, w.Code)
			}
		})
	}
	wg.Wait()
}
