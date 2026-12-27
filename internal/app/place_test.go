package app

import "testing"

func TestParsePlaces(t *testing.T) {
	got, err := parsePlaces([]byte(`{"homelist":[{"id":"7","name":"1 High Street","dids":["9"],"roomlist":[{"name":"Garden","dids":["1","2"]}]}],
		"share_home_list":[{"id":"8","name":"Cabin","roomlist":[{"name":"Porch","dids":["3"]}]}]}`))
	if err != nil || got["1"] != (place{"7", "1 High Street", "Garden"}) || got["9"] != (place{"7", "1 High Street", ""}) || got["3"].Room != "Porch" || len(got) != 4 {
		t.Fatal(got, err)
	}
	if _, err = parsePlaces([]byte("nope")); err == nil {
		t.Fatal("expected an error")
	}
}
