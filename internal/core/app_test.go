package core

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

type mockFeature struct {
	name    string
	initErr error
	log     *[]string
}

func (m *mockFeature) Name() string { return m.name }
func (m *mockFeature) Init(context.Context) error {
	*m.log = append(*m.log, "init:"+m.name)
	return m.initErr
}
func (m *mockFeature) Close() error {
	*m.log = append(*m.log, "close:"+m.name)
	return nil
}

func TestAppLifecycleAndRollback(t *testing.T) {
	var log []string
	app := New(Options{
		Features: []Feature{
			&mockFeature{name: "a", log: &log},
			&mockFeature{name: "b", log: &log},
		},
	})
	if err := app.Start(context.Background()); err != nil {
		t.Fatalf("Start 失败: %v", err)
	}
	if err := app.Close(); err != nil {
		t.Fatalf("Close 失败: %v", err)
	}
	want := []string{"init:a", "init:b", "close:b", "close:a"}
	if !reflect.DeepEqual(log, want) {
		t.Fatalf("生命周期顺序不符: got=%v want=%v", log, want)
	}

	var rollbackLog []string
	app2 := New(Options{
		Features: []Feature{
			&mockFeature{name: "first", log: &rollbackLog},
			&mockFeature{name: "bad", initErr: errors.New("boom"), log: &rollbackLog},
		},
	})
	if err := app2.Start(context.Background()); err == nil {
		t.Fatal("预期 Start 返回错误")
	}
	wantRollback := []string{"init:first", "init:bad", "close:first"}
	if !reflect.DeepEqual(rollbackLog, wantRollback) {
		t.Fatalf("回滚顺序不符: got=%v want=%v", rollbackLog, wantRollback)
	}
}
