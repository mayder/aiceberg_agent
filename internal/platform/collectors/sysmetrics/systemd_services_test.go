package sysmetrics

import (
	"reflect"
	"testing"
)

func TestParseSystemdServicesReportsActiveState(t *testing.T) {
	output := `redis.service                 loaded active running Redis Broker
aiceberg-redis-cache.service  loaded failed failed  Redis Cache
nginx.service                 loaded active running
broken.service                loaded failed
unexpected.socket             loaded active running
`
	want := []serviceSnap{
		{Name: "redis.service", Status: "active"},
		{Name: "aiceberg-redis-cache.service", Status: "failed"},
		{Name: "nginx.service", Status: "active"},
	}
	if got := parseSystemdServices(output); !reflect.DeepEqual(got, want) {
		t.Fatalf("services = %#v, want %#v", got, want)
	}
}
