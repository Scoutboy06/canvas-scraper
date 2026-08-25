package canvas

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestCoursesFollowsPaginationAndAuthenticates(t *testing.T) {
	t.Helper()
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer secret" {
			t.Errorf("Authorization = %q", got)
		}
		switch r.URL.Query().Get("page") {
		case "2":
			fmt.Fprint(w, `[{"id":2,"name":"Second"}]`)
		default:
			w.Header().Set("Link", fmt.Sprintf(`<%s/api/v1/courses?page=2>; rel="next", <%s/api/v1/courses?page=2>; rel="last"`, server.URL, server.URL))
			fmt.Fprint(w, `[{"id":1,"name":"First"}]`)
		}
	}))
	defer server.Close()

	client, err := NewClient(server.URL, "secret", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	courses, err := client.Courses(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(courses) != 2 || courses[0].ID != 1 || courses[1].ID != 2 {
		t.Fatalf("unexpected courses: %#v", courses)
	}
}

func TestAPIErrorIncludesStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "no access", http.StatusForbidden)
	}))
	defer server.Close()
	client, err := NewClient(server.URL, "secret", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Course(context.Background(), 1)
	if err == nil || !IsUnavailable(err) {
		t.Fatalf("expected unavailable API error, got %v", err)
	}
}

func TestNextLink(t *testing.T) {
	header := `<https://canvas.example/api/v1/courses?page=1>; rel="current", <https://canvas.example/api/v1/courses?page=2>; rel="next"`
	if got := nextLink(header); got != "https://canvas.example/api/v1/courses?page=2" {
		t.Fatalf("nextLink() = %q", got)
	}
}
