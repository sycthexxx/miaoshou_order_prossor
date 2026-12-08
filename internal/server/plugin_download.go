package server

import (
	"archive/zip"
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"
)

const pluginZipLimit = 20 << 20

type pluginPackage struct {
	Filename string `json:"filename"`
	Version  string `json:"version"`
	Size     int    `json:"size"`
}

func registerPluginDownload(mux *http.ServeMux, db *sql.DB) {
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS procurement_plugin (
	  id INTEGER PRIMARY KEY CHECK(id=1), filename TEXT NOT NULL,
	  version TEXT NOT NULL, content BLOB NOT NULL, uploaded_at INTEGER NOT NULL
	)`); err != nil {
		log.Printf("初始化采购插件下载失败: %v", err)
	}
	mux.HandleFunc("GET /api/workspace/procurement-plugin", func(w http.ResponseWriter, r *http.Request) {
		var entry pluginPackage
		err := db.QueryRowContext(r.Context(), `SELECT filename,version,length(content) FROM procurement_plugin WHERE id=1`).Scan(&entry.Filename, &entry.Version, &entry.Size)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			send(w, http.StatusOK, nil)
		case err != nil:
			send(w, http.StatusInternalServerError, map[string]string{"error": "无法读取插件版本"})
		default:
			send(w, http.StatusOK, entry)
		}
	})
	mux.HandleFunc("GET /api/workspace/procurement-plugin/download", func(w http.ResponseWriter, r *http.Request) {
		var filename string
		var content []byte
		var uploadedAt int64
		err := db.QueryRowContext(r.Context(), `SELECT filename,content,uploaded_at FROM procurement_plugin WHERE id=1`).Scan(&filename, &content, &uploadedAt)
		if errors.Is(err, sql.ErrNoRows) {
			send(w, http.StatusNotFound, map[string]string{"error": "管理员尚未上传采购插件"})
			return
		}
		if err != nil {
			send(w, http.StatusInternalServerError, map[string]string{"error": "读取采购插件失败"})
			return
		}
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
		http.ServeContent(w, r, filename, time.Unix(uploadedAt, 0), bytes.NewReader(content))
	})
	mux.HandleFunc("PUT /api/workspace/procurement-plugin", func(w http.ResponseWriter, r *http.Request) {
		if !currentUser(r).IsAdmin {
			send(w, http.StatusForbidden, map[string]string{"error": "仅管理员可以上传采购插件"})
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, pluginZipLimit+(1<<16))
		reader, err := r.MultipartReader()
		if err != nil {
			send(w, http.StatusBadRequest, map[string]string{"error": "请选择采购插件 ZIP 文件"})
			return
		}
		part, err := reader.NextPart()
		if err != nil || part.FormName() != "file" {
			send(w, http.StatusBadRequest, map[string]string{"error": "缺少采购插件 ZIP 文件"})
			return
		}
		filename := path.Base(strings.ReplaceAll(part.FileName(), "\\", "/"))
		if len(filename) > 255 || !strings.EqualFold(path.Ext(filename), ".zip") {
			send(w, http.StatusBadRequest, map[string]string{"error": "请选择 .zip 格式的采购插件"})
			return
		}
		data, err := io.ReadAll(io.LimitReader(part, pluginZipLimit+1))
		if err != nil || len(data) == 0 || len(data) > pluginZipLimit {
			send(w, http.StatusBadRequest, map[string]string{"error": "ZIP 文件为空、传输不完整或超过 20 MB"})
			return
		}
		version, err := extensionZipVersion(data)
		if err != nil {
			send(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		_, err = db.ExecContext(r.Context(), `INSERT INTO procurement_plugin(id,filename,version,content,uploaded_at) VALUES(1,?,?,?,?)
		 ON CONFLICT(id) DO UPDATE SET filename=excluded.filename,version=excluded.version,content=excluded.content,uploaded_at=excluded.uploaded_at`,
			filename, version, data, time.Now().Unix())
		if err != nil {
			send(w, http.StatusInternalServerError, map[string]string{"error": "保存采购插件失败"})
			return
		}
		send(w, http.StatusOK, pluginPackage{Filename: filename, Version: version, Size: len(data)})
	})
}

func extensionZipVersion(data []byte) (string, error) {
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", errors.New("无法读取 ZIP 文件")
	}
	var manifest *zip.File
	for _, entry := range archive.File {
		if path.Base(entry.Name) != "manifest.json" || strings.Count(entry.Name, "/") > 1 || strings.HasPrefix(entry.Name, "__MACOSX/") {
			continue
		}
		if manifest != nil {
			return "", errors.New("ZIP 内包含多个扩展，请上传单个插件")
		}
		manifest = entry
	}
	if manifest == nil || manifest.UncompressedSize64 > 64<<10 {
		return "", errors.New("请上传包含 manifest.json 的 Chrome 扩展 ZIP")
	}
	file, err := manifest.Open()
	if err != nil {
		return "", errors.New("无法读取插件清单")
	}
	defer file.Close()
	var meta struct {
		ManifestVersion int    `json:"manifest_version"`
		Name            string `json:"name"`
		Version         string `json:"version"`
	}
	content, err := io.ReadAll(io.LimitReader(file, (64<<10)+1))
	if err != nil || len(content) > 64<<10 || json.Unmarshal(content, &meta) != nil ||
		(meta.ManifestVersion != 2 && meta.ManifestVersion != 3) || strings.TrimSpace(meta.Name) == "" || strings.TrimSpace(meta.Version) == "" || len(meta.Version) > 64 {
		return "", errors.New("Chrome 扩展清单缺少有效的名称或版本")
	}
	return meta.Version, nil
}
