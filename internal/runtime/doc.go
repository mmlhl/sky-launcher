// Package runtime 负责游戏镜像隔离、无 Steam PE 桩生成、动态 RVA 定位、抢先 Hook 与并发冷启动调度。
// 约束：禁止依赖 core、auth、ui 或 feature/*。
package runtime
