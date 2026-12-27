// @summary WebView2 Profile 裁剪、Cookie 校验与原子替换单元测试
package win

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func writeTestFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("创建测试父目录失败 (%s): %v", path, err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("写入测试文件失败 (%s): %v", path, err)
	}
}

func TestHasSavedCookies(t *testing.T) {
	t.Run("空目录与空白路径", func(t *testing.T) {
		if HasSavedCookies("") {
			t.Fatal("空路径不应判定存在 Cookies")
		}
		emptyDir := t.TempDir()
		if HasSavedCookies(emptyDir) {
			t.Fatal("空目录不应判定存在 Cookies")
		}
	})

	t.Run("零字节Cookies文件", func(t *testing.T) {
		dir := t.TempDir()
		writeTestFile(t, filepath.Join(dir, "EBWebView", "Default", "Network", "Cookies"), nil)
		if HasSavedCookies(dir) {
			t.Fatal("零字节 Cookies 文件不应判定为有效")
		}
	})

	t.Run("非空Network_Cookies文件", func(t *testing.T) {
		dir := t.TempDir()
		writeTestFile(t, filepath.Join(dir, "EBWebView", "Default", "Network", "Cookies"), []byte("SQLite format 3"))
		if !HasSavedCookies(dir) {
			t.Fatal("非空 Network/Cookies 应判定为存在")
		}
	})

	t.Run("非空旧版Default_Cookies回退文件", func(t *testing.T) {
		dir := t.TempDir()
		writeTestFile(t, filepath.Join(dir, "EBWebView", "Default", "Cookies"), []byte("cookie-data"))
		if !HasSavedCookies(dir) {
			t.Fatal("非空 Default/Cookies 回退路径应判定为存在")
		}
	})
}

func TestSlimWebViewProfile(t *testing.T) {
	dir := t.TempDir()

	// 必须严格保留的核心登录态文件与目录
	preserved := map[string][]byte{
		filepath.Join("EBWebView", "Local State"):                                    []byte(`{"os_crypt":{"encrypted_key":"abc"}}`),
		filepath.Join("EBWebView", "Default", "Preferences"):                         []byte(`{"session":{"restore_on_startup":1}}`),
		filepath.Join("EBWebView", "Default", "Network", "Cookies"):                  []byte("cookies-payload-123"),
		filepath.Join("EBWebView", "Default", "Network", "Cookies-journal"):          []byte("journal"),
		filepath.Join("EBWebView", "Default", "Network", "TransportSecurity"):        []byte("{}"),
		filepath.Join("EBWebView", "Default", "Local Storage", "leveldb", "001.ldb"): []byte("local-storage-data"),
		filepath.Join("EBWebView", "Default", "IndexedDB", "site.db", "001.log"):     []byte("indexed-db-data"),
	}
	for rel, content := range preserved {
		writeTestFile(t, filepath.Join(dir, rel), content)
	}

	// 应当被清理的非认证缓存/组件目录与文件
	bulky := map[string][]byte{
		filepath.Join("EBWebView", "Crashpad", "reports", "dump.dmp"):        bytes.Repeat([]byte("A"), 2048),
		filepath.Join("EBWebView", "ShaderCache", "data_0"):                  bytes.Repeat([]byte("B"), 1024),
		filepath.Join("EBWebView", "GraphiteDawnCache", "cache.bin"):         bytes.Repeat([]byte("C"), 512),
		filepath.Join("EBWebView", "WidevineCdm", "4.10.0", "widevine.dll"):  bytes.Repeat([]byte("D"), 4096),
		filepath.Join("EBWebView", "Default", "Cache", "Cache_Data", "f_01"): bytes.Repeat([]byte("E"), 8192),
		filepath.Join("EBWebView", "Default", "Code Cache", "js", "01.bin"):  bytes.Repeat([]byte("F"), 1024),
		filepath.Join("EBWebView", "Default", "GPUCache", "data_1"):          bytes.Repeat([]byte("G"), 2048),
		filepath.Join("EBWebView", "Default", "Service Worker", "sw.db"):     bytes.Repeat([]byte("H"), 512),
		filepath.Join("EBWebView", "Default", "History"):                     bytes.Repeat([]byte("I"), 256),
		filepath.Join("EBWebView", "Default", "Favicons"):                    bytes.Repeat([]byte("J"), 256),
		filepath.Join("EBWebView", "Default", "Web Data"):                    bytes.Repeat([]byte("K"), 256),
	}
	var expectedFreed int64
	for rel, content := range bulky {
		writeTestFile(t, filepath.Join(dir, rel), content)
		expectedFreed += int64(len(content))
	}

	freed := SlimWebViewProfile(dir)
	if freed != expectedFreed {
		t.Fatalf("释放字节数不匹配: got=%d want=%d", freed, expectedFreed)
	}

	// 验证冗余目录/文件已被移除
	for _, rel := range []string{
		filepath.Join("EBWebView", "Crashpad"),
		filepath.Join("EBWebView", "ShaderCache"),
		filepath.Join("EBWebView", "GraphiteDawnCache"),
		filepath.Join("EBWebView", "WidevineCdm"),
		filepath.Join("EBWebView", "Default", "Cache"),
		filepath.Join("EBWebView", "Default", "Code Cache"),
		filepath.Join("EBWebView", "Default", "GPUCache"),
		filepath.Join("EBWebView", "Default", "Service Worker"),
		filepath.Join("EBWebView", "Default", "History"),
		filepath.Join("EBWebView", "Default", "Favicons"),
		filepath.Join("EBWebView", "Default", "Web Data"),
	} {
		if _, err := os.Stat(filepath.Join(dir, rel)); !os.IsNotExist(err) {
			t.Fatalf("冗余目录或文件未被删除: %s (err=%v)", rel, err)
		}
	}

	// 验证核心登录态完整保留
	for rel, want := range preserved {
		got, err := os.ReadFile(filepath.Join(dir, rel))
		if err != nil {
			t.Fatalf("核心文件丢失: %s (%v)", rel, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("核心文件内容被破坏 (%s): got=%q want=%q", rel, got, want)
		}
	}
}

func TestMoveOrReplaceProfileDir(t *testing.T) {
	t.Run("同路径直接返回成功", func(t *testing.T) {
		dir := t.TempDir()
		cookiePath := filepath.Join(dir, "EBWebView", "Default", "Network", "Cookies")
		writeTestFile(t, cookiePath, []byte("same-path-cookie"))
		if err := MoveOrReplaceProfileDir(dir, filepath.Join(dir, ".", "EBWebView", "..")); err != nil {
			t.Fatalf("同路径迁移应返回 nil: %v", err)
		}
		if !HasSavedCookies(dir) {
			t.Fatal("同路径迁移不应破坏现有 Cookies")
		}
	})

	t.Run("目标不存在时直接迁移并裁剪", func(t *testing.T) {
		root := t.TempDir()
		srcDir := filepath.Join(root, "tmp_profile")
		dstDir := filepath.Join(root, "nested", "channel_profile")

		writeTestFile(t, filepath.Join(srcDir, "EBWebView", "Local State"), []byte("local-state"))
		writeTestFile(t, filepath.Join(srcDir, "EBWebView", "Default", "Preferences"), []byte("prefs"))
		writeTestFile(t, filepath.Join(srcDir, "EBWebView", "Default", "Network", "Cookies"), []byte("new-cookies"))
		writeTestFile(t, filepath.Join(srcDir, "EBWebView", "Default", "Cache", "trash.bin"), []byte("trash-data"))

		if err := MoveOrReplaceProfileDir(srcDir, dstDir); err != nil {
			t.Fatalf("MoveOrReplaceProfileDir 失败: %v", err)
		}

		if _, err := os.Stat(srcDir); !os.IsNotExist(err) {
			t.Fatalf("源目录迁移后应当被移除: %v", err)
		}
		if !HasSavedCookies(dstDir) {
			t.Fatal("目标目录缺少有效 Cookies")
		}
		if _, err := os.Stat(filepath.Join(dstDir, "EBWebView", "Default", "Cache")); !os.IsNotExist(err) {
			t.Fatal("迁移时未先清理冗余 Cache 目录")
		}
		got, err := os.ReadFile(filepath.Join(dstDir, "EBWebView", "Default", "Network", "Cookies"))
		if err != nil || string(got) != "new-cookies" {
			t.Fatalf("目标 Cookies 内容不匹配: got=%q err=%v", got, err)
		}
	})

	t.Run("目标已存在时用新Cookies完整替换旧目录", func(t *testing.T) {
		root := t.TempDir()
		srcDir := filepath.Join(root, "src_profile")
		dstDir := filepath.Join(root, "dst_profile")

		// 构造旧目标目录
		writeTestFile(t, filepath.Join(dstDir, "EBWebView", "Local State"), []byte("old-state"))
		writeTestFile(t, filepath.Join(dstDir, "EBWebView", "Default", "Network", "Cookies"), []byte("old-cookies"))
		writeTestFile(t, filepath.Join(dstDir, "EBWebView", "Default", "Local Storage", "old.ldb"), []byte("old-ls"))

		// 构造新源目录
		writeTestFile(t, filepath.Join(srcDir, "EBWebView", "Local State"), []byte("new-state"))
		writeTestFile(t, filepath.Join(srcDir, "EBWebView", "Default", "Preferences"), []byte("new-prefs"))
		writeTestFile(t, filepath.Join(srcDir, "EBWebView", "Default", "Network", "Cookies"), []byte("new-cookies-v2"))
		writeTestFile(t, filepath.Join(srcDir, "EBWebView", "Default", "Local Storage", "new.ldb"), []byte("new-ls"))
		writeTestFile(t, filepath.Join(srcDir, "EBWebView", "Default", "IndexedDB", "idb.dat"), []byte("new-idb"))

		if err := MoveOrReplaceProfileDir(srcDir, dstDir); err != nil {
			t.Fatalf("替换已存在目标目录失败: %v", err)
		}

		if _, err := os.Stat(srcDir); !os.IsNotExist(err) {
			t.Fatalf("源目录替换后应当消失: %v", err)
		}
		if _, err := os.Stat(dstDir + ".bak"); !os.IsNotExist(err) {
			t.Fatalf("临时备份目录应当被清理: %v", err)
		}
		gotCookies, err := os.ReadFile(filepath.Join(dstDir, "EBWebView", "Default", "Network", "Cookies"))
		if err != nil || string(gotCookies) != "new-cookies-v2" {
			t.Fatalf("新 Cookies 未覆盖旧 Cookies: got=%q err=%v", gotCookies, err)
		}
		if _, err := os.Stat(filepath.Join(dstDir, "EBWebView", "Default", "Local Storage", "old.ldb")); !os.IsNotExist(err) {
			t.Fatal("旧目录中的残留文件应当被替换清除")
		}
		gotState, err := os.ReadFile(filepath.Join(dstDir, "EBWebView", "Local State"))
		if err != nil || string(gotState) != "new-state" {
			t.Fatalf("Local State 未更新: got=%q err=%v", gotState, err)
		}
	})

	t.Run("源目录非关键文件被占锁时降级复制核心认证数据", func(t *testing.T) {
		root := t.TempDir()
		srcDir := filepath.Join(root, "locked_src")
		dstDir := filepath.Join(root, "locked_dst")

		writeTestFile(t, filepath.Join(dstDir, "EBWebView", "Default", "Network", "Cookies"), []byte("stale-cookie"))
		writeTestFile(t, filepath.Join(srcDir, "EBWebView", "Local State"), []byte("fresh-state"))
		writeTestFile(t, filepath.Join(srcDir, "EBWebView", "Default", "Preferences"), []byte("fresh-prefs"))
		writeTestFile(t, filepath.Join(srcDir, "EBWebView", "Default", "Network", "Cookies"), []byte("fresh-cookie"))
		writeTestFile(t, filepath.Join(srcDir, "EBWebView", "Default", "Local Storage", "001.ldb"), []byte("fresh-ls"))
		writeTestFile(t, filepath.Join(srcDir, "EBWebView", "Default", "IndexedDB", "001.log"), []byte("fresh-idb"))

		// 持有源目录内一个非核心文件的句柄，模拟 msedgewebview2 子进程尚未退出导致的重命名锁。
		lockedPath := filepath.Join(srcDir, "EBWebView", "Default", "LOCK")
		writeTestFile(t, lockedPath, []byte("lock"))
		f, err := os.Open(lockedPath)
		if err != nil {
			t.Fatalf("打开测试锁文件失败: %v", err)
		}
		defer f.Close()

		if err := MoveOrReplaceProfileDir(srcDir, dstDir); err != nil {
			t.Fatalf("文件锁降级复制应成功: %v", err)
		}
		gotCookies, err := os.ReadFile(filepath.Join(dstDir, "EBWebView", "Default", "Network", "Cookies"))
		if err != nil || string(gotCookies) != "fresh-cookie" {
			t.Fatalf("降级复制后 Cookies 未更新: got=%q err=%v", gotCookies, err)
		}
		gotIDB, err := os.ReadFile(filepath.Join(dstDir, "EBWebView", "Default", "IndexedDB", "001.log"))
		if err != nil || string(gotIDB) != "fresh-idb" {
			t.Fatalf("降级复制后 IndexedDB 缺失: got=%q err=%v", gotIDB, err)
		}
	})
}
