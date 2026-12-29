package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTechnitium(t *testing.T) {
	mux := http.NewServeMux()
	answer := func(path, body string) {
		mux.HandleFunc("GET /api/dhcp/"+path, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("token") != "good" {
				body := `{"status":"invalid-token","errorMessage":"Invalid token or session expired."}`
				fmt.Fprint(w, body)
				return
			}
			fmt.Fprintf(w, `{"response":%s,"status":"ok"}`, body)
		})
	}
	answer("scopes/list", `{"scopes":[{"name":"lan-a","enabled":true}]}`)
	answer("scopes/get", `{"name":"lan-a","reservedLeases":[
		{"hostName":"nas.home","hardwareAddress":"02-00-5E-10-00-01","address":"192.168.70.21","comments":""},
		{"hostName":null,"hardwareAddress":"02-00-5E-10-00-02","address":"192.168.70.22","comments":null},
		{"hostName":"bad name!","hardwareAddress":"nonsense","address":"192.168.70.23"}]}`)
	answer("leases/list", `{"leases":[
		{"scope":"lan-a","type":"Reserved","hardwareAddress":"02-00-5E-10-00-01","address":"192.168.70.21","hostName":"nas.home"},
		{"scope":"lan-a","type":"Dynamic","hardwareAddress":"02-00-5E-10-00-04","address":"192.168.70.104","hostName":"NAS"}]}`)
	s := httptest.NewServer(mux)
	defer s.Close()
	host := strings.TrimPrefix(s.URL, "http://")

	got, err := technitium(context.Background(), host, "good", true)
	want := "[{02:00:5e:10:00:01 192.168.70.21 nas} {02:00:5e:10:00:02 192.168.70.22 } {02:00:5e:10:00:04 192.168.70.104 }]"
	if err != nil || fmt.Sprint(got) != want {
		t.Errorf("got %v, %v\nwant %s", got, err, want)
	}
	if _, err := technitium(context.Background(), host, "secret-token", false); err == nil || strings.Contains(err.Error(), "secret-token") {
		t.Errorf("a wrong token must be refused without showing it: %v", err)
	}
	if _, err := technitium(context.Background(), "8.8.8.8", "good", false); err == nil {
		t.Error("the token must never leave the home network")
	}
}
