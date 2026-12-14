package mysql

import (
	"strings"
	"testing"
)

func TestParseMySQLDSN(t *testing.T) {
	cases := []struct {
		dsn                       string
		user, pass, net, addr, db string
	}{
		{"root:shakedown@tcp(127.0.0.1:32769)/shakedown?parseTime=true", "root", "shakedown", "tcp", "127.0.0.1:32769", "shakedown"},
		{"alice:pw@tcp(db.internal:3307)/app", "alice", "pw", "tcp", "db.internal:3307", "app"},
		{"bob@unix(/var/run/mysqld.sock)/app?x=1", "bob", "", "unix", "/var/run/mysqld.sock", "app"},
	}
	for _, tc := range cases {
		p, err := parseMySQLDSN(tc.dsn)
		if err != nil {
			t.Fatalf("parse %q: %v", tc.dsn, err)
		}
		if p.user != tc.user || p.pass != tc.pass || p.network != tc.net || p.addr != tc.addr || p.db != tc.db {
			t.Errorf("parseMySQLDSN(%q) = %+v, want user=%q pass=%q net=%q addr=%q db=%q",
				tc.dsn, p, tc.user, tc.pass, tc.net, tc.addr, tc.db)
		}
	}
	if _, err := parseMySQLDSN("root@tcp/db"); err == nil {
		t.Error("malformed DSN should error")
	}
}

func TestMySQLDrillDSNRebuild(t *testing.T) {
	p, err := parseMySQLDSN("root:shakedown@tcp(127.0.0.1:32769)/shakedown?parseTime=true")
	if err != nil {
		t.Fatal(err)
	}
	got := p.drillDSN("shakedown_drill_ab12")
	want := "root:shakedown@tcp(127.0.0.1:32769)/shakedown_drill_ab12?parseTime=true"
	if got != want {
		t.Errorf("drillDSN = %q, want %q", got, want)
	}
	args := strings.Join(p.clientArgs(), " ")
	if !strings.Contains(args, "-h 127.0.0.1") || !strings.Contains(args, "-P 32769") || !strings.Contains(args, "-uroot") {
		t.Errorf("clientArgs = %q", args)
	}

	u, err := parseMySQLDSN("bob@unix(/run/mysqld.sock)/app")
	if err != nil {
		t.Fatal(err)
	}
	if args := strings.Join(u.clientArgs(), " "); !strings.Contains(args, "--socket=/run/mysqld.sock") {
		t.Errorf("unix clientArgs = %q", args)
	}
}
