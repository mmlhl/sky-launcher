// @summary 可插拔特性统一生命周期接口契约
package core

import "context"

// Feature 定义可插拔特性的统一生命周期契约。
// 任何 internal/feature/* 模块均通过结构化类型实现本接口，无需反向导入 core。
type Feature interface {
	Name() string
	Init(ctx context.Context) error
	Close() error
}
