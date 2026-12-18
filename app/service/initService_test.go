package service

import (
	mysqldriver "github.com/go-sql-driver/mysql"
	"testing"
)

func TestValidateInitRequest(t *testing.T) {
	valid := &InitDatabaseRequest{Host: "127.0.0.1", Port: 3306, User: "root", Name: "later_ctl"}
	if err := validateInitRequest(valid); err != nil {
		t.Fatalf("expected valid request, got %v", err)
	}

	cases := []InitDatabaseRequest{
		{Host: "", Port: 3306, User: "root", Name: "later_ctl"},
		{Host: "127.0.0.1", Port: 0, User: "root", Name: "later_ctl"},
		{Host: "127.0.0.1", Port: 70000, User: "root", Name: "later_ctl"},
		{Host: "127.0.0.1", Port: 3306, User: "", Name: "later_ctl"},
		{Host: "127.0.0.1", Port: 3306, User: "root", Name: ""},
		{Host: "127.0.0.1", Port: 3306, User: "root", Name: "bad-name;drop"},
	}
	for i, c := range cases {
		if err := validateInitRequest(&c); err == nil {
			t.Errorf("case %d expected error for %+v", i, c)
		}
	}
}

func TestBuildMySQLDSN(t *testing.T) {
	req := &InitDatabaseRequest{Host: "db.local", Port: 3307, User: "app", Password: "p@ss", Name: "later_ctl"}
	dsn := buildMySQLDSN(req, req.Name)
	cfg, err := mysqldriver.ParseDSN(dsn)
	if err != nil {
		t.Fatalf("ParseDSN(%q) failed: %v", dsn, err)
	}
	if cfg.User != "app" || cfg.Passwd != "p@ss" || cfg.DBName != "later_ctl" || cfg.Addr != "db.local:3307" {
		t.Fatalf("unexpected parsed dsn config: %+v", cfg)
	}
	if cfg.ParseTime != true {
		t.Fatalf("parseTime should be true")
	}
}
