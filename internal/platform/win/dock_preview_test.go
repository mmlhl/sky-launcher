// @summary 验证任务栏实时预览缩放、Alpha 补齐及瞬态系统窗过滤纯逻辑
package win

import "testing"

func TestDockFitAspectAndScaleBGRA(t *testing.T) {
	w, h := dockFitAspect(1920, 1080, 200, 120)
	if w != 200 || h != 112 {
		t.Fatalf("横屏缩略图等比缩放异常: got=%dx%d want=200x112", w, h)
	}
	w2, h2 := dockFitAspect(800, 1200, 200, 120)
	if w2 != 80 || h2 != 120 {
		t.Fatalf("竖屏缩略图等比缩放异常: got=%dx%d want=80x120", w2, h2)
	}

	src := make([]byte, 4*4*4)
	for i := 0; i < len(src); i += 4 {
		src[i] = 10
		src[i+1] = 20
		src[i+2] = 30
		src[i+3] = 0 // 模拟 GDI 输出未填充 alpha
	}
	scaled := dockScaleBGRA(src, 4, 4, 2, 2)
	if len(scaled) != 2*2*4 {
		t.Fatalf("缩放缓冲长度异常: %d", len(scaled))
	}
	for i := 0; i < len(scaled); i += 4 {
		if scaled[i] != 10 || scaled[i+1] != 20 || scaled[i+2] != 30 || scaled[i+3] != 255 {
			t.Fatalf("缩放像素或 Alpha 补齐异常 at %d: %v", i, scaled[i:i+4])
		}
	}
}

func TestDockIgnoredTransientClasses(t *testing.T) {
	for _, cls := range []string{"IME", "MSCTFIME UI", "Shell_TrayWnd", "TaskListThumbnailWnd", "#32768"} {
		if !dockIsIgnoredTransientClass(cls) {
			t.Fatalf("应忽略系统瞬态窗类: %s", cls)
		}
	}
	for _, cls := range []string{"Chrome_WidgetWin_1", "TgcMainWindow", "Notepad"} {
		if dockIsIgnoredTransientClass(cls) {
			t.Fatalf("不应忽略普通外部应用窗类: %s", cls)
		}
	}
}
