package webdav

import (
	"bytes"
	"context"
	"encoding/xml"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"shine/internal/i18n"
)

const (
	MaxBackupBytes = 32 << 20 // 32 MiB cap for WebDAV backup downloads
)

// ClientConfig configures an RFC 4918 WebDAV client using HTTP Basic Auth.
type ClientConfig struct {
	BaseURL  string
	Username string
	Password string
	Dir      string
	HTTP     *http.Client
}

// RemoteBackup describes one remote backup archive found via WebDAV PROPFIND.
type RemoteBackup struct {
	Name     string
	Size     int64
	Modified time.Time
}

// Client talks to a WebDAV server using Go's standard net/http + encoding/xml.
type Client struct {
	baseURL  *url.URL
	dirParts []string
	username string
	password string
	http     *http.Client
}

// NewClient validates BaseURL (HTTPS required except loopback) and builds a WebDAV Client.
func NewClient(cfg ClientConfig) (*Client, error) {
	rawURL := strings.TrimSpace(cfg.BaseURL)
	if rawURL == "" {
		return nil, i18n.Errorf("WebDAV 服务器地址不能为空", "the WebDAV server URL cannot be empty")
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Host == "" {
		return nil, i18n.Errorf("无效的 WebDAV 地址：%q", "invalid WebDAV URL: %q", rawURL)
	}
	switch strings.ToLower(parsed.Scheme) {
	case "https":
	case "http":
		if !isLoopbackHost(parsed.Hostname()) {
			return nil, i18n.Errorf(
				"为保护订阅与凭据，远程 WebDAV 必须使用 HTTPS 地址（仅本机回环允许 HTTP）",
				"to protect profiles and credentials, a remote WebDAV server must use HTTPS (plain HTTP is allowed only for loopback)",
			)
		}
	default:
		return nil, i18n.Errorf("不支持的协议 %q（需为 https://）", "unsupported scheme %q (expected https://)", parsed.Scheme)
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	if parsed.Path == "" {
		parsed.Path = "/"
	}

	dir := strings.Trim(strings.TrimSpace(strings.ReplaceAll(cfg.Dir, `\`, "/")), "/")
	var dirParts []string
	if dir != "" {
		for _, seg := range strings.Split(dir, "/") {
			seg = strings.TrimSpace(seg)
			if seg == "" || seg == "." {
				continue
			}
			if seg == ".." {
				return nil, i18n.Errorf("无效的远程目录：%q", "invalid remote folder: %q", cfg.Dir)
			}
			dirParts = append(dirParts, seg)
		}
	}

	httpCli := cfg.HTTP
	if httpCli == nil {
		httpCli = &http.Client{Timeout: 30 * time.Second}
	}
	return &Client{
		baseURL:  parsed,
		dirParts: dirParts,
		username: strings.TrimSpace(cfg.Username),
		password: cfg.Password,
		http:     httpCli,
	}, nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (c *Client) targetURL(extra ...string) string {
	u := *c.baseURL
	segs := make([]string, 0, len(c.dirParts)+len(extra))
	segs = append(segs, c.dirParts...)
	segs = append(segs, extra...)
	basePath := strings.TrimRight(u.Path, "/")
	for _, s := range segs {
		basePath += "/" + url.PathEscape(s)
	}
	if basePath == "" {
		basePath = "/"
	}
	u.Path = basePath
	u.RawPath = ""
	return u.String()
}

func (c *Client) dirURL(depth int) string {
	u := *c.baseURL
	basePath := strings.TrimRight(u.Path, "/")
	for i := 0; i < depth && i < len(c.dirParts); i++ {
		basePath += "/" + url.PathEscape(c.dirParts[i])
	}
	if !strings.HasSuffix(basePath, "/") {
		basePath += "/"
	}
	u.Path = basePath
	u.RawPath = ""
	return u.String()
}

func (c *Client) do(ctx context.Context, method, rawURL string, headers map[string]string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return nil, err
	}
	if c.username != "" || c.password != "" {
		req.SetBasicAuth(c.username, c.password)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return c.http.Do(req)
}

// EnsureDir checks and creates the configured WebDAV subdirectory collection via MKCOL.
func (c *Client) EnsureDir(ctx context.Context) error {
	for i := 1; i <= len(c.dirParts); i++ {
		resp, err := c.do(ctx, "MKCOL", c.dirURL(i), nil, nil)
		if err != nil {
			return i18n.Errorf("创建 WebDAV 目录失败: %w", "failed to create the WebDAV folder: %w", err)
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusCreated, http.StatusOK, http.StatusNoContent,
			http.StatusMethodNotAllowed, http.StatusConflict:
			// 405 Method Not Allowed (standard RFC 4918) means collection already exists.
			continue
		case http.StatusUnauthorized, http.StatusForbidden:
			return i18n.Errorf("WebDAV 认证失败（HTTP %d）", "WebDAV authentication failed (HTTP %d)", resp.StatusCode)
		default:
			return i18n.Errorf("创建 WebDAV 目录返回 HTTP %d", "creating the WebDAV folder returned HTTP %d", resp.StatusCode)
		}
	}
	return nil
}

// TestConnection verifies credentials and ensures the backup directory is reachable.
func (c *Client) TestConnection(ctx context.Context) error {
	propBody := `<?xml version="1.0" encoding="utf-8"?><D:propfind xmlns:D="DAV:"><D:prop><D:resourcetype/></D:prop></D:propfind>`
	resp, err := c.do(ctx, "PROPFIND", c.dirURL(len(c.dirParts)), map[string]string{
		"Depth":        "0",
		"Content-Type": "application/xml; charset=utf-8",
	}, strings.NewReader(propBody))
	if err != nil {
		return i18n.Errorf("连接 WebDAV 失败: %w", "failed to reach the WebDAV server: %w", err)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 8192))
	_ = resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusMultiStatus, http.StatusOK:
		return nil
	case http.StatusNotFound:
		if err := c.EnsureDir(ctx); err != nil {
			return err
		}
		return nil
	case http.StatusUnauthorized, http.StatusForbidden:
		return i18n.Errorf("WebDAV 认证失败（HTTP %d）", "WebDAV authentication failed (HTTP %d)", resp.StatusCode)
	default:
		return i18n.Errorf("WebDAV 服务器返回 HTTP %d", "the WebDAV server returned HTTP %d", resp.StatusCode)
	}
}

// UploadBackup ensures the target directory exists and uploads a backup archive via HTTP PUT.
func (c *Client) UploadBackup(ctx context.Context, name string, data []byte) error {
	if err := validateBackupFilename(name); err != nil {
		return err
	}
	if err := c.EnsureDir(ctx); err != nil {
		return err
	}
	resp, err := c.do(ctx, http.MethodPut, c.targetURL(name), map[string]string{
		"Content-Type": "application/zip",
	}, bytes.NewReader(data))
	if err != nil {
		return i18n.Errorf("上传 WebDAV 备份失败: %w", "failed to upload the WebDAV backup: %w", err)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK, http.StatusCreated, http.StatusNoContent:
		return nil
	case http.StatusUnauthorized, http.StatusForbidden:
		return i18n.Errorf("WebDAV 认证失败（HTTP %d）", "WebDAV authentication failed (HTTP %d)", resp.StatusCode)
	default:
		return i18n.Errorf("上传备份失败（HTTP %d）", "backup upload failed (HTTP %d)", resp.StatusCode)
	}
}

// DownloadBackup downloads a named backup ZIP from the configured WebDAV directory.
func (c *Client) DownloadBackup(ctx context.Context, name string) ([]byte, error) {
	if err := validateBackupFilename(name); err != nil {
		return nil, err
	}
	resp, err := c.do(ctx, http.MethodGet, c.targetURL(name), nil, nil)
	if err != nil {
		return nil, i18n.Errorf("下载 WebDAV 备份失败: %w", "failed to download the WebDAV backup: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, i18n.Errorf("WebDAV 认证失败（HTTP %d）", "WebDAV authentication failed (HTTP %d)", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, i18n.Errorf("下载备份失败（HTTP %d）", "backup download failed (HTTP %d)", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxBackupBytes+1))
	if err != nil {
		return nil, i18n.Errorf("读取备份内容失败: %w", "failed to read the backup contents: %w", err)
	}
	if int64(len(data)) > MaxBackupBytes {
		return nil, i18n.Errorf("备份文件超过大小上限（%d MiB）", "the backup exceeds the size limit (%d MiB)", MaxBackupBytes>>20)
	}
	return data, nil
}

// DeleteBackup removes a backup archive from the configured WebDAV directory.
func (c *Client) DeleteBackup(ctx context.Context, name string) error {
	if err := validateBackupFilename(name); err != nil {
		return err
	}
	resp, err := c.do(ctx, http.MethodDelete, c.targetURL(name), nil, nil)
	if err != nil {
		return i18n.Errorf("删除 WebDAV 备份失败: %w", "failed to delete the WebDAV backup: %w", err)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK, http.StatusNoContent, http.StatusAccepted, http.StatusNotFound:
		return nil
	case http.StatusUnauthorized, http.StatusForbidden:
		return i18n.Errorf("WebDAV 认证失败（HTTP %d）", "WebDAV authentication failed (HTTP %d)", resp.StatusCode)
	default:
		return i18n.Errorf("删除备份失败（HTTP %d）", "backup deletion failed (HTTP %d)", resp.StatusCode)
	}
}

// ListBackups queries the configured WebDAV directory (Depth: 1) and returns ZIP archives newest first.
func (c *Client) ListBackups(ctx context.Context) ([]RemoteBackup, error) {
	propBody := `<?xml version="1.0" encoding="utf-8"?><D:propfind xmlns:D="DAV:"><D:prop><D:getcontentlength/><D:getlastmodified/><D:resourcetype/></D:prop></D:propfind>`
	resp, err := c.do(ctx, "PROPFIND", c.dirURL(len(c.dirParts)), map[string]string{
		"Depth":        "1",
		"Content-Type": "application/xml; charset=utf-8",
	}, strings.NewReader(propBody))
	if err != nil {
		return nil, i18n.Errorf("拉取 WebDAV 备份列表失败: %w", "failed to fetch the WebDAV backup list: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, i18n.Errorf("WebDAV 认证失败（HTTP %d）", "WebDAV authentication failed (HTTP %d)", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusMultiStatus && resp.StatusCode != http.StatusOK {
		return nil, i18n.Errorf("拉取备份列表失败（HTTP %d）", "fetching the backup list failed (HTTP %d)", resp.StatusCode)
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, i18n.Errorf("读取 WebDAV 列表失败: %w", "failed to read the WebDAV listing: %w", err)
	}
	return parsePropfindBackups(raw, c.dirURL(len(c.dirParts)))
}

type davMultistatus struct {
	Responses []davResponse `xml:"response"`
}

type davResponse struct {
	Href      string        `xml:"href"`
	Propstats []davPropstat `xml:"propstat"`
}

type davPropstat struct {
	Status string  `xml:"status"`
	Prop   davProp `xml:"prop"`
}

type davProp struct {
	ContentLength string          `xml:"getcontentlength"`
	LastModified  string          `xml:"getlastmodified"`
	ResourceType  davResourceType `xml:"resourcetype"`
}

type davResourceType struct {
	Collection *struct{} `xml:"collection"`
}

func parsePropfindBackups(xmlBytes []byte, dirRawURL string) ([]RemoteBackup, error) {
	var ms davMultistatus
	if err := xml.Unmarshal(xmlBytes, &ms); err != nil {
		return nil, i18n.Errorf("解析 WebDAV XML 响应失败: %w", "failed to parse the WebDAV XML response: %w", err)
	}
	dirParsed, _ := url.Parse(dirRawURL)
	dirPath := ""
	if dirParsed != nil {
		dirPath = strings.TrimRight(dirParsed.Path, "/")
	}

	seen := map[string]bool{}
	var out []RemoteBackup
	for _, r := range ms.Responses {
		href := strings.TrimSpace(r.Href)
		if href == "" {
			continue
		}
		hrefPath := href
		if u, err := url.Parse(href); err == nil && u.Path != "" {
			hrefPath = u.Path
		}
		if decoded, err := url.PathUnescape(hrefPath); err == nil {
			hrefPath = decoded
		}
		cleanHref := strings.TrimRight(hrefPath, "/")
		if cleanHref == dirPath || strings.HasSuffix(href, "/") {
			continue
		}
		base := path.Base(cleanHref)
		if !strings.HasSuffix(strings.ToLower(base), ".zip") {
			continue
		}
		if err := validateBackupFilename(base); err != nil {
			continue
		}
		var size int64
		var mod time.Time
		isCol := false
		for _, ps := range r.Propstats {
			if ps.Prop.ResourceType.Collection != nil {
				isCol = true
			}
			if ps.Prop.ContentLength != "" {
				if n, err := strconv.ParseInt(strings.TrimSpace(ps.Prop.ContentLength), 10, 64); err == nil && n >= 0 {
					size = n
				}
			}
			if ps.Prop.LastModified != "" {
				if t, ok := parseDAVTime(ps.Prop.LastModified); ok {
					mod = t
				}
			}
		}
		if isCol || seen[base] {
			continue
		}
		seen[base] = true
		out = append(out, RemoteBackup{Name: base, Size: size, Modified: mod})
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Modified.Equal(out[j].Modified) {
			return out[i].Modified.After(out[j].Modified)
		}
		return out[i].Name > out[j].Name
	})
	return out, nil
}

func parseDAVTime(raw string) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	for _, layout := range []string{
		http.TimeFormat,
		time.RFC1123Z,
		time.RFC1123,
		time.RFC3339,
		time.RFC3339Nano,
	} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func validateBackupFilename(name string) error {
	if name == "" || strings.ContainsAny(name, `/\`) || name == "." || name == ".." {
		return i18n.Errorf("无效的备份文件名：%q", "invalid backup file name: %q", name)
	}
	if !strings.HasSuffix(strings.ToLower(name), ".zip") {
		return i18n.Errorf("备份文件必须为 .zip 格式：%q", "a backup file must be a .zip: %q", name)
	}
	return nil
}
