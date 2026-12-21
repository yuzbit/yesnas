package containers

import "testing"

func TestKeepSecrets(t *testing.T) {
	before := `services:
  koel:
    environment:
      DB_PASSWORD: "old-1"
      APP_KEY: "base64:old"
  database:
    environment:
      MARIADB_ROOT_PASSWORD: "old-1"
      MARIADB_PASSWORD: "old-1"
      - TOKEN=old-t
`
	now := `services:
  koel:
    environment:
      DB_HOST: "database"
      DB_PASSWORD: "new-1"
      APP_KEY: "base64:new"
  database:
    environment:
      MARIADB_ROOT_PASSWORD: "new-1"
      MARIADB_PASSWORD: "new-1"
      MARIADB_USER: koel
      NEW_SECRET: "fresh"
      - TOKEN=new-t
`
	want := `services:
  koel:
    environment:
      DB_HOST: "database"
      DB_PASSWORD: "old-1"
      APP_KEY: "base64:old"
  database:
    environment:
      MARIADB_ROOT_PASSWORD: "old-1"
      MARIADB_PASSWORD: "old-1"
      MARIADB_USER: koel
      NEW_SECRET: "fresh"
      - TOKEN=old-t
`
	if got := keepSecrets(now, before); got != want {
		t.Errorf("got:\n%s", got)
	}
	if got := keepSecrets(now, ""); got != now {
		t.Error("nothing kept: unchanged")
	}
}
