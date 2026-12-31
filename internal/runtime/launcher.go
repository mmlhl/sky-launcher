// @summary 运行时实例模型与单/多开启动器接口定义
package runtime

import (
	"context"
	"time"

	"sky-launcher/internal/platform/win"
)

// LaunchSpec 定义单实例启动所需参数（不反向依赖 auth 包）。
type LaunchSpec struct {
	InstanceID        string
	Label             string
	GameDir           string
	MirrorDir         string
	AppDataDir        string
	Channel           string
	PlayerID          string
	Alias             string
	Token             string
	SteamFree         bool
	SkipHook          bool
	LaunchStagger     time.Duration
	MaxLaunchFailures int
	QualityMode       string
	QualityFps        int
	DisplayMode       string
	AutoEnter         *bool
	ProxyURL          string
	Env               map[string]string
	MaskTitle         bool
	Locale            string
	SteamLang         string
}

// Instance 表示一个已拉起的游戏进程运行摘要。
type Instance struct {
	InstanceID        string    `json:"instance_id"`
	Label             string    `json:"label,omitempty"`
	Channel           string    `json:"channel"`
	PID               uint32    `json:"pid"`
	HWND              uintptr   `json:"hwnd,omitempty"`
	Status            string    `json:"status"`
	SteamClientLoaded bool      `json:"steamclient_loaded"`
	HookCount         uint32    `json:"hook_count"`
	HookCleaned       bool      `json:"hook_cleaned"`
	UsedStub          bool      `json:"used_stub"`
	Recovered         bool      `json:"recovered,omitempty"`
	TgcUUID           string    `json:"tgc_uuid,omitempty"`
	StartedAt         time.Time `json:"started_at"`
}

// Launcher 定义单开、平滑错峰多开、查询、接管与停止的标准契约。
type Launcher interface {
	Launch(ctx context.Context, spec LaunchSpec) (*Instance, error)
	LaunchBatch(ctx context.Context, specs []LaunchSpec) ([]*Instance, error)
	List() []Instance
	Stop(ctx context.Context, instanceID string) error
	Recover(mirrorRoot string, knownLabels map[string]string, mask bool) []Instance
	UpdateWindowTitles(mask bool)
	UpdateInstanceLabel(instanceID, label string, mask bool)
	Arrange(mode string, cols, rows int, smallWin bool, minW, minH int) (int, error)
	ArrangeWhenReady(instanceIDs []string, mode string, cols, rows int, smallWin bool, minW, minH int)
	ArrangeByRectsWhenReady(targets map[string]win.WindowRect, zOrder map[string]int, smallWin bool, minW, minH int)
	CleanupIdleMirrors(mirrorRoot string)
}
