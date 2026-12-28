package helper

import "testing"

func TestParseEngineVersion(t *testing.T) {
	cases := []struct {
		engine, out, want string
	}{
		{"postgres", "postgres (PostgreSQL) 17.6 (Debian 17.6-0+deb13u1)", "17.6"},
		{"postgres", "psql (PostgreSQL) 16.10", "16.10"},
		{"postgres", "postgres (PostgreSQL) 18", "18"},
		{"mariadb", "/usr/sbin/mariadbd  Ver 11.8.3-MariaDB-0+deb13u1 for debian-linux-gnu on x86_64 (Debian 13)", "11.8.3"},
		{"mariadb", "mariadb from 11.8.3-MariaDB, client 15.2 for debian-linux-gnu (x86_64)", "11.8.3"},
		{"mariadb", "mysql  Ver 15.1 Distrib 10.11.11-MariaDB, for Linux (x86_64)", "10.11.11"},
		{"mariadb", "/usr/sbin/mysqld  Ver 8.0.41 for Linux on x86_64 (MySQL Community Server - GPL)", "8.0.41"},
		{"valkey", "Valkey server v=8.1.1 sha=00000000:0 malloc=jemalloc-5.3.0 bits=64 build=abc", "8.1.1"},
		{"valkey", "Redis server v=7.2.4 sha=00000000:0 malloc=jemalloc-5.3.0 bits=64 build=abc", "7.2.4"},
		{"valkey", "valkey-cli 8.1.1", "8.1.1"},
		{"valkey", "", ""},
	}
	for _, c := range cases {
		if got := ParseEngineVersion(c.engine, c.out); got != c.want {
			t.Errorf("ParseEngineVersion(%q, %q) = %q, want %q", c.engine, c.out, got, c.want)
		}
	}
}

func TestPgMajorOrdersNumerically(t *testing.T) {
	if pgMajor("/usr/lib/postgresql/17/bin/postgres") != 17 || pgMajor("/usr/pgsql-9/bin/postgres") != 9 || pgMajor("postgres") != 0 {
		t.Fatal("pgMajor parse")
	}
}
