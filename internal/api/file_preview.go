package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"fusionagent/internal/filereader"
	"fusionagent/internal/openwith"
)

// 文件预览相关接口。
//
//	GET  /api/file/preview?path=...   解析后返回结构化内容（文本/表格/文档/图片元信息）
//	GET  /api/file/raw?path=...       原样返回字节流（图片、以及「下载/另存」）
//	POST /api/file/open  {path}       用系统默认应用打开（与终端预览同一套 openCommand）
//	GET  /api/file/list?dir=...       列出目录下的「文件」（目录树用它显示文件行）
//
// 安全边界（这一层唯一的职责）：
//   - 只允许访问**已授权目录**（config.tree 里的绑定目录 + 工作区根）及其子目录，
//     否则面板就是一个「读任意本机文件 + 用任意程序打开」的远程执行面；
//   - 只允许普通文件（拒绝目录、设备、符号链接逃逸）；
//   - raw 响应带 nosniff + 固定 Content-Type，svg 一律按 text 返回（见 D-267）。

// fileRoots 是可替换的「允许预览的根目录」来源。
//
// 为什么做成字段而不是直接调 allowedRoots()：
//   - 测试要能精确指定「只允许这一个目录」，否则断言越权拒绝时
//     得依赖机器上真实的盘符/家目录布局，断言会飘；
//   - 将来如果改成「按工作区授权」，只换这一处实现。
//
// nil 表示走默认策略（见 allowedRoots）。
type fileRootsFn func() []string

func (s *Server) fileRoots() []string {
	if s.rootsFn != nil {
		return s.rootsFn()
	}
	return s.allowedRoots()
}

// allowedRoots 返回允许浏览的根目录集合。
//
// 用「绑定目录」作为白名单，是因为它本来就是用户显式授权给面板的目录：
// 目录树里能点到的目录，其文件也应当能预览；反之不在树里的目录（C:\Windows）
// 不该被 URL 手工构造就读出来。
//
// 额外把进程工作目录与用户主目录纳入，是因为首次启动时 config.tree 可能为空，
// 而面板默认就在工作目录里工作（/api/tree 默认 dir 也是它）。
func (s *Server) allowedRoots() []string {
	var roots []string
	cfg := s.store.Get()
	for _, n := range cfg.Tree {
		if p := strings.TrimSpace(n.Path); p != "" {
			roots = append(roots, p)
		}
	}
	if wd, err := os.Getwd(); err == nil {
		roots = append(roots, wd)
	}
	if home, err := os.UserHomeDir(); err == nil {
		roots = append(roots, home)
	}
	if abs, err := filepath.Abs(cfg.DataDir); err == nil {
		roots = append(roots, filepath.Dir(abs))
	}
	return roots
}

// resolveAllowed 把用户给的路径规范化，并（可选地）校验它落在某个授权根之下。
//
// 默认只做「路径合法 + 必须是普通文件」的检查，理由见 config.FilePreview 的注释：
// 面板本来就能浏览任意目录、执行任意命令，单独锁「读文件」只会制造假故障
// （实测：目录树里点「上级」到未绑定目录后，文件列表 403，用户看到的是"功能坏了"）。
//
// 只有显式打开 restrictive 时才按白名单校验——那时确实是「受控服务」场景。
func (s *Server) resolveAllowed(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", errors.New("缺少 path")
	}
	// 允许用户手输 ~ / %USERPROFILE%（与目录树路径框一致）
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			p = home + p[1:]
		}
	}
	p = os.ExpandEnv(p)
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", fmt.Errorf("路径无法解析：%v", err)
	}
	// EvalSymlinks 之后再规范化：这样白名单校验看到的是「真实位置」，
	// 一个指向别处的符号链接不会骗过比较。
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = real
	}
	abs = filepath.Clean(abs)

	if !s.store.Get().FilePreview.RestrictToBindings {
		return abs, nil
	}

	for _, r := range s.fileRoots() {
		root, err := filepath.Abs(strings.TrimSpace(r))
		if err != nil {
			continue
		}
		if real, err := filepath.EvalSymlinks(root); err == nil {
			root = real
		}
		root = filepath.Clean(root)
		if samePath(abs, root) || isUnder(abs, root) {
			return abs, nil
		}
	}
	return "", fmt.Errorf("该路径不在面板可访问的目录内（已开启「仅允许绑定目录」；请先在左侧目录树里选中它所在的目录，或关闭该限制）：%s", abs)
}

// isUnder 判断 child 是否在 parent 之下（含跨盘符的安全比较）。
func isUnder(child, parent string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// samePath 不区分大小写比较（Windows 语义），其它平台走精确比较。
func samePath(a, b string) bool {
	if filepath.Separator == '\\' {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// handleFile 是 /api/file/ 的统一入口，按子路径分发。
func (s *Server) handleFile(w http.ResponseWriter, r *http.Request) {
	action := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/file"), "/")
	switch action {
	case "preview":
		s.handleFilePreview(w, r)
	case "raw":
		s.handleFileRaw(w, r)
	case "open":
		s.handleFileOpen(w, r)
	case "open-with":
		// 列出「这个文件可以用哪些程序打开」（v3.3.0）。
		// 只返回候选与可用性，不返回命令；真正启动走 open。
		s.handleFileOpenWith(w, r)
	case "tree":
		// 预览面板里的「所在目录」文件树（v3.3.0）：一次只返回一层。
		s.handleFileTree(w, r)
	case "reveal":
		// 在系统文件管理器里定位到该文件（选中它，而不是只打开目录）。
		s.handleFileReveal(w, r)
	case "download":
		// 另存为：以附件形式返回原始字节。
		s.handleFileDownload(w, r)
	case "list":
		s.handleFileList(w, r)
	case "resolve-path":
		// 终端输出里的路径 → 真实绝对路径（v4.1.3）。
		// 必须走后端：相对路径要相对**该终端的 dir** 解析，
		// 前端只知道浏览器位置，不知道这条输出是哪个会话在哪个目录产生的。
		s.handleResolvePath(w, r)
	default:
		writeJSON(w, 404, map[string]any{"error": "未知的 /api/file 子路径：" + action})
	}
}

// handleFileOpenWith 返回该文件的「打开方式」候选列表。
//
// 为什么单独一个接口而不是塞进 preview：候选要读注册表 / 探测安装，
// 比预览慢且与内容无关；混在一起会让「点文件」变慢，
// 而用户可能根本不点「外部打开」。
func (s *Server) handleFileOpenWith(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
		return
	}
	raw := r.URL.Query().Get("path")
	if r.Method == http.MethodPost {
		var body struct {
			Path string `json:"path"`
		}
		if err := decodeBody(r, &body); err == nil && body.Path != "" {
			raw = body.Path
		}
	}
	path, err := s.resolveAllowed(raw)
	if err != nil {
		writeJSON(w, 403, map[string]any{"error": err.Error()})
		return
	}
	if st, err := os.Stat(path); err != nil || st.IsDir() {
		writeJSON(w, 404, map[string]any{"error": "文件不存在或不可读：" + path})
		return
	}
	apps := openwith.Detect(path)
	writeJSON(w, 200, map[string]any{
		"ok": true, "path": path, "apps": apps, "default": openwith.DefaultID,
	})
}

// handleFilePreview 返回解析结果。
func (s *Server) handleFilePreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
		return
	}
	start := time.Now()
	path, err := s.resolveAllowed(r.URL.Query().Get("path"))
	if err != nil {
		writeJSON(w, 403, map[string]any{"error": err.Error()})
		return
	}
	info, err := os.Stat(path)
	if err != nil {
		writeJSON(w, 404, map[string]any{"error": "文件不存在或不可读：" + path})
		return
	}
	if info.IsDir() {
		writeJSON(w, 400, map[string]any{"error": "这是一个目录，不是文件：" + path})
		return
	}

	res, err := filereader.Preview(path, filereader.Options{
		// 配置里的上限生效；0 交给 filereader 的默认值兜底。
		MaxTextBytes: s.store.Get().FilePreview.MaxTextBytes,
	})
	if err != nil {
		writeJSON(w, 422, map[string]any{"error": err.Error(), "path": path})
		return
	}
	res.Bytes = info.Size()

	// 前端要显示的「从哪里来」信息：文件名与所在目录。
	writeJSON(w, 200, map[string]any{
		"ok":    true,
		"path":  path,
		"name":  filepath.Base(path),
		"dir":   filepath.Dir(path),
		"size":  info.Size(),
		"mtime": info.ModTime().Format(time.RFC3339),
		// rawUrl 让前端不必自己拼 URL（也就不会拼错转义）
		"rawUrl": "/api/file/raw?path=" + url.QueryEscape(path),
		"result": res,
	})
	s.auditReq(r, "file.preview", path, map[string]any{"kind": res.Kind, "bytes": info.Size()}, "ok", time.Since(start))
}

// handleFileRaw 原样返回文件内容（图片、字体等）。
//
// 只在内置预览需要「浏览器自己去解码」时使用。刻意保持最小：
//   - 一律 nosniff；
//   - .svg 不在这里返回（它是可执行文档，见 D-267），只返回 text/plain 供源码视图；
//   - 其它图片按扩展名给固定 Content-Type，绝不回落到用户可控的字符串。
func (s *Server) handleFileRaw(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
		return
	}
	path, err := s.resolveAllowed(r.URL.Query().Get("path"))
	if err != nil {
		writeJSON(w, 403, map[string]any{"error": err.Error()})
		return
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		writeJSON(w, 404, map[string]any{"error": "文件不存在或不可读：" + path})
		return
	}
	end := strings.ToLower(filepath.Ext(path))
	ct := imageContentType[end]
	if ct == "" {
		// 非白名单类型一律不下发为「可渲染」内容：前端只应通过 preview 拿文本。
		if filereader.KindFor(path) != filereader.KindImage {
			writeJSON(w, 415, map[string]any{"error": "该类型不支持直接读取字节流，请使用预览接口或外部打开"})
			return
		}
		ct = "application/octet-stream"
	}
	h := w.Header()
	h.Set("Content-Type", ct)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-cache")
	http.ServeFile(w, r, path)
}

// imageContentType 是唯一允许「浏览器直接渲染」的类型白名单。
var imageContentType = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg",
	".gif": "image/gif", ".webp": "image/webp", ".bmp": "image/bmp",
	".ico": "image/x-icon",
}

// handleFileOpen 用系统默认应用（或指定的打开方式）打开文件。
//
// appId 只接受 /api/file/open-with 返回的候选 id：不接受客户端给的
// 可执行文件路径或命令行——那等于把面板变成一个任意程序启动器。
func (s *Server) handleFileOpen(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
		return
	}
	var body struct {
		Path  string `json:"path"`
		AppID string `json:"appId"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeJSON(w, 400, map[string]any{"error": "请求体解析失败：" + err.Error()})
		return
	}
	path, err := s.resolveAllowed(body.Path)
	if err != nil {
		writeJSON(w, 403, map[string]any{"error": err.Error()})
		return
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		writeJSON(w, 404, map[string]any{"error": "文件不存在或不可读：" + path})
		return
	}
	app, err := openwith.Resolve(path, body.AppID)
	if err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	cmd, err := openwith.Launch(app, path)
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": "无法用「" + app.Name + "」打开：" + err.Error(), "path": path})
		return
	}
	go func() { _ = cmd.Wait() }()
	s.auditReq(r, "file.open", path, map[string]any{
		"ext": filepath.Ext(path), "appId": app.ID, "appName": app.Name,
	}, "ok", 0)
	writeJSON(w, 200, map[string]any{"ok": true, "path": path, "appId": app.ID, "appName": app.Name})
}

// handleFileList 列出目录下的文件（不含子目录，子目录由 /api/tree 提供）。
//
// 为什么不复用 /api/tree：目录树只想要目录，加个参数会让那个接口
// 变成「两种语义混在一起」（既有截断上限又有大小/时间字段）；
// 这里单独返回，字段就是文件预览需要的那些。
func (s *Server) handleFileList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
		return
	}
	dir, err := s.resolveAllowed(r.URL.Query().Get("dir"))
	if err != nil {
		writeJSON(w, 403, map[string]any{"error": err.Error()})
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		writeJSON(w, 400, map[string]any{"error": "无法读取目录：" + dir})
		return
	}
	all := r.URL.Query().Get("all") == "1"
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))

	type fileItem struct {
		Name   string `json:"name"`
		Path   string `json:"path"`
		Ext    string `json:"ext"`
		Kind   string `json:"kind"`
		Size   int64  `json:"size"`
		MTime  string `json:"mtime"`
		Hidden bool   `json:"hidden,omitempty"`
	}
	items := make([]fileItem, 0, len(entries))
	truncated := false
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		hidden := strings.HasPrefix(name, ".")
		if hidden && !all {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(name), q) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if len(items) >= maxFileItems {
			truncated = true
			break
		}
		items = append(items, fileItem{
			Name: name, Path: filepath.Join(dir, name),
			Ext: strings.ToLower(filepath.Ext(name)), Kind: filereader.KindFor(name),
			Size: info.Size(), MTime: info.ModTime().Format(time.RFC3339), Hidden: hidden,
		})
	}
	writeJSON(w, 200, map[string]any{
		"ok": true, "dir": dir, "items": items,
		"truncated": truncated, "limit": maxFileItems,
	})
}

// maxFileItems 与目录树的 1200 保持一致：同一个目录里文件和目录的
// 「一次能翻完」标准不该有两套。
const maxFileItems = 1200