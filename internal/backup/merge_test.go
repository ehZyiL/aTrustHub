package backup

import (
	"errors"
	"strings"
	"testing"

	"github.com/ehzyil/connect-hub/internal/model"
)

func point(id, name, server string) model.AccessPoint {
	return model.AccessPoint{ID: id, Name: name, Server: server, Port: 443, Username: "u"}
}

func payloadOf(points ...model.AccessPoint) Payload {
	p := Payload{Settings: model.DefaultSettings(), Points: points,
		Secrets: map[string]string{}, Meta: map[string]int64{}, Tombstones: map[string]int64{}}
	for _, item := range points {
		p.Meta[item.ID] = 100
	}
	return p
}

func TestMergeAddsPointsFromBothSides(t *testing.T) {
	base := payloadOf(point("a", "A", "a.example.com"))
	local := payloadOf(point("a", "A", "a.example.com"), point("b", "B", "b.example.com"))
	local.Meta["b"] = 200
	remote := payloadOf(point("a", "A", "a.example.com"), point("c", "C", "c.example.com"))
	remote.Meta["c"] = 210

	result, err := Merge(base, local, remote, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := result.Payload.PointIDs(); strings.Join(got, ",") != "a,b,c" {
		t.Fatalf("合并结果不对：%v", got)
	}
	if result.Conflicts != nil {
		t.Fatalf("不该有冲突：%+v", result.Conflicts)
	}
}

func TestMergeDeletionWinsWhenNewer(t *testing.T) {
	base := payloadOf(point("a", "A", "a.example.com"))
	local := Payload{Settings: model.DefaultSettings(), Secrets: map[string]string{},
		Meta: map[string]int64{}, Tombstones: map[string]int64{"a": 300}}
	remote := payloadOf(point("a", "A", "a.example.com"))

	result, err := Merge(base, local, remote, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Payload.Points) != 0 {
		t.Fatalf("删除没有传播：%+v", result.Payload.Points)
	}
	if result.Payload.Tombstones["a"] != 300 {
		t.Fatalf("删除标记没留下：%+v", result.Payload.Tombstones)
	}
}

func TestMergeEditNewerThanDeletionSurvives(t *testing.T) {
	base := payloadOf(point("a", "A", "a.example.com"))
	local := payloadOf(point("a", "A", "changed.example.com"))
	local.Meta["a"] = 400
	remote := Payload{Settings: model.DefaultSettings(), Secrets: map[string]string{},
		Meta: map[string]int64{}, Tombstones: map[string]int64{"a": 200}}

	result, err := Merge(base, local, remote, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Payload.Points) != 1 || result.Payload.Points[0].Server != "changed.example.com" {
		t.Fatalf("更晚的修改应该保留：%+v", result.Payload.Points)
	}
}

func TestMergeConflictingEditsKeepsBoth(t *testing.T) {
	base := payloadOf(point("a", "A", "a.example.com"))
	local := payloadOf(point("a", "A-local", "local.example.com"))
	local.Meta["a"] = 200
	local.Origin = "台式机"
	remote := payloadOf(point("a", "A-remote", "remote.example.com"))
	remote.Meta["a"] = 300
	remote.Origin = "笔记本"

	result, err := Merge(base, local, remote, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Payload.Points) != 2 {
		t.Fatalf("冲突应保留两份，实际 %+v", result.Payload.Points)
	}
	// 后写的（远端 300）拿到原 ID，先写的变成副本。
	winner, _ := result.Payload.Point("a")
	if winner.Server != "remote.example.com" {
		t.Fatalf("后写者应保留原 ID：%+v", winner)
	}
	var copyOf model.AccessPoint
	for _, item := range result.Payload.Points {
		if item.ID != "a" {
			copyOf = item
		}
	}
	if !strings.Contains(copyOf.Name, "来自 台式机") {
		t.Fatalf("副本名字应标出来源：%+v", copyOf)
	}
	if len(result.Conflicts) != 1 || result.Conflicts[0].Kind != "point" {
		t.Fatalf("应记一条冲突：%+v", result.Conflicts)
	}
}

func TestMergeShrinkGuardBlocksMassDeletion(t *testing.T) {
	points := make([]model.AccessPoint, 10)
	for index := range points {
		id := string(rune('a' + index))
		points[index] = point(id, id, id+".example.com")
	}
	base := payloadOf(points...)
	local := payloadOf(points[0])
	for _, item := range points[1:] {
		local.Tombstones[item.ID] = 300
	}
	remote := payloadOf(points...)

	if _, err := Merge(base, local, remote, false); !errors.Is(err, ErrShrink) {
		t.Fatalf("应被缩水保护拦下，实际 %v", err)
	}
	result, err := Merge(base, local, remote, true)
	if err != nil {
		t.Fatalf("强制后应该放行：%v", err)
	}
	if len(result.Payload.Points) != 1 {
		t.Fatalf("强制删除后应只剩 1 个：%+v", result.Payload.Points)
	}
}

func TestMergeIgnoresDeviceLocalSettings(t *testing.T) {
	base := payloadOf()
	local := payloadOf()
	local.Settings.ListenHost = "0.0.0.0"
	local.Settings.AggregatePort = 2080
	remote := payloadOf()
	remote.Settings.ListenHost = "127.0.0.1"
	remote.Settings.AggregatePort = 1080

	result, err := Merge(base, local, remote, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Conflicts) != 0 {
		t.Fatalf("设备本地字段不该算冲突：%+v", result.Conflicts)
	}
	if result.Payload.Settings.ListenHost != "0.0.0.0" {
		t.Fatalf("本机的监听地址应保留：%q", result.Payload.Settings.ListenHost)
	}
}

func TestMergeSettingsLastWriterWins(t *testing.T) {
	base := payloadOf()
	base.Settings.Appearance = "system"
	local := payloadOf()
	local.Settings.Appearance = "dark"
	local.SettingsAt = 100
	remote := payloadOf()
	remote.Settings.Appearance = "light"
	remote.SettingsAt = 200

	result, err := Merge(base, local, remote, false)
	if err != nil {
		t.Fatal(err)
	}
	if result.Payload.Settings.Appearance != "light" {
		t.Fatalf("更晚的设置应生效：%q", result.Payload.Settings.Appearance)
	}
	if len(result.Conflicts) != 1 || result.Conflicts[0].Kind != "settings" {
		t.Fatalf("应记一条设置冲突：%+v", result.Conflicts)
	}
}

func TestMergeSecretConflictKeepsLocal(t *testing.T) {
	base := payloadOf()
	base.Secrets["pw:a"] = "old"
	local := payloadOf()
	local.Secrets["pw:a"] = "local-new"
	remote := payloadOf()
	remote.Secrets["pw:a"] = "remote-new"

	result, err := Merge(base, local, remote, false)
	if err != nil {
		t.Fatal(err)
	}
	if result.Payload.Secrets["pw:a"] != "local-new" {
		t.Fatalf("冲突时应保留本机：%q", result.Payload.Secrets["pw:a"])
	}
	found := false
	for _, conflict := range result.Conflicts {
		if conflict.Kind == "secret" {
			found = true
		}
	}
	if !found {
		t.Fatalf("应记一条密钥冲突：%+v", result.Conflicts)
	}
}

func TestMergeDeletionNotResurrectedByOlderCopy(t *testing.T) {
	// 一端删掉接入点并同步过，另一端拿着旧副本再加回来，删除标记要能压住它。
	base := payloadOf(point("a", "A", "a.example.com"))
	local := Payload{Settings: model.DefaultSettings(), Secrets: map[string]string{},
		Meta: map[string]int64{}, Tombstones: map[string]int64{"a": 500}}
	remote := payloadOf(point("a", "A", "a.example.com"))
	remote.Meta["a"] = 100

	result, err := Merge(base, local, remote, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Payload.Points) != 0 {
		t.Fatalf("旧副本不该复活已删除的接入点：%+v", result.Payload.Points)
	}
}

func TestKeepDeviceLocalRestoresLocalValues(t *testing.T) {
	local := model.DefaultSettings()
	local.ListenHost = "127.0.0.1"
	local.AggregatePort = 1080
	local.CaptureMode = model.CaptureModeSystem
	incoming := model.DefaultSettings()
	incoming.ListenHost = "0.0.0.0"
	incoming.AggregatePort = 2080
	incoming.CaptureMode = model.CaptureModeOff
	incoming.Appearance = "dark"

	got := KeepDeviceLocal(incoming, local)
	if got.ListenHost != "127.0.0.1" || got.AggregatePort != 1080 || got.CaptureMode != model.CaptureModeSystem {
		t.Fatalf("设备本地字段没保住：%+v", got)
	}
	if got.Appearance != "dark" {
		t.Fatal("可漫游字段应保留远端值")
	}
}
