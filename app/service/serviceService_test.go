package service

import (
	"later_ctl/app/model"
	"testing"
)

func TestIsPortConflict(t *testing.T) {
	fpmA := &model.ServiceModel{Name: "fpm-a", Port: 80}
	fpmB := &model.ServiceModel{Name: "fpm-b", Port: 80}
	fpmNoPort := &model.ServiceModel{Name: "fpm-c"}
	managed := &model.ServiceModel{Name: "go-app", Port: 80, CmdStart: "./start.sh"}

	cases := []struct {
		name      string
		candidate *model.ServiceModel
		existing  *model.ServiceModel
		want      bool
	}{
		{"two commandless share port", fpmA, fpmB, false},
		{"commandless no port", fpmNoPort, managed, false},
		{"managed conflicts with commandless", managed, fpmA, true},
		{"commandless conflicts with managed", fpmA, managed, true},
		{"two managed conflict", managed, &model.ServiceModel{Name: "go-b", Port: 80, CmdStart: "./start.sh"}, true},
	}
	for _, c := range cases {
		if got := isPortConflict(c.candidate, c.existing); got != c.want {
			t.Errorf("%s: isPortConflict = %v, want %v", c.name, got, c.want)
		}
	}
}
