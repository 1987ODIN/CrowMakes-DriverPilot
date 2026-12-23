package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf16"
)

type Notify func(string)

func digest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func copyChecked(ctx context.Context, in io.Reader, path string, p Package, notify Notify) error {
	out, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		out.Close()
		if !ok {
			os.Remove(path)
		}
	}()
	h := sha256.New()
	w := io.MultiWriter(out, h)
	limit := int64(2 << 30)
	if p.Key == "bios" {
		limit = 128 << 20
	}
	buffer := make([]byte, 128<<10)
	var total int64
	var last time.Time
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n, rerr := in.Read(buffer)
		if n > 0 {
			total += int64(n)
			if total > limit {
				return errors.New("tamanho do ficheiro inesperado")
			}
			if _, err = w.Write(buffer[:n]); err != nil {
				return err
			}
			if time.Since(last) > 350*time.Millisecond {
				if p.Size > 0 {
					notify(fmt.Sprintf("A transferir %s  ·  %.1f MB  ·  %d%%", p.Title, float64(total)/1e6, min(int64(99), total*100/p.Size)))
				} else {
					notify(fmt.Sprintf("A transferir %s  ·  %.1f MB", p.Title, float64(total)/1e6))
				}
				last = time.Now()
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return rerr
		}
	}
	if hex.EncodeToString(h.Sum(nil)) != p.SHA {
		return errors.New("o SHA-256 difere do que a MSI publicou. Volta a verificar")
	}
	if err = out.Close(); err != nil {
		return err
	}
	ok = true
	return nil
}

var badSegment = rx("^(CON|PRN|AUX|NUL|COM[0-9¹²³]|LPT[0-9¹²³])([.]|$)")

func safeName(s string) (string, error) {
	s = strings.TrimSuffix(strings.ReplaceAll(s, "\\", "/"), "/")
	if len(s) > 400 || strings.ContainsAny(s, "\x00:*?\"<>|") {
		return "", errors.New("nome de ficheiro inválido")
	}
	for _, seg := range strings.Split(s, "/") {
		if seg == "" || strings.HasSuffix(seg, " ") || strings.HasSuffix(seg, ".") || badSegment.MatchString(seg) {
			return "", errors.New("caminho ZIP rejeitado")
		}
	}
	name := filepath.FromSlash(s)
	if !filepath.IsLocal(name) {
		return "", errors.New("caminho externo ao ZIP")
	}
	return name, nil
}
func extract(ctx context.Context, file, root string, bios bool) error {
	z, err := zip.OpenReader(file)
	if err != nil {
		return err
	}
	defer z.Close()
	if len(z.File) > 30000 || len(z.File) == 0 {
		return errors.New("número de ficheiros inesperado")
	}
	limit := uint64(5 << 30)
	if bios {
		limit = 160 << 20
	}
	if err = os.Mkdir(root, 0700); err != nil {
		return err
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer dir.Close()
	seen := map[string]bool{}
	for _, entry := range z.File {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		name, err := safeName(entry.Name)
		if err != nil {
			return err
		}
		if entry.Mode().IsDir() {
			if err = dir.MkdirAll(name, 0700); err != nil {
				return err
			}
			continue
		}
		if !entry.Mode().IsRegular() || seen[strings.ToUpper(name)] || entry.UncompressedSize64 > limit {
			return errors.New("ficheiro ZIP inválido, repetido ou demasiado grande")
		}
		limit -= entry.UncompressedSize64
		seen[strings.ToUpper(name)] = true
		if err = dir.MkdirAll(filepath.Dir(name), 0700); err != nil {
			return err
		}
		f, err := entry.Open()
		if err != nil {
			return err
		}
		target, err := dir.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			f.Close()
			return err
		}
		n, err := io.Copy(target, io.LimitReader(f, int64(entry.UncompressedSize64)+1))
		f.Close()
		e := target.Close()
		if err != nil {
			return err
		}
		if e != nil {
			return e
		}
		if n != int64(entry.UncompressedSize64) {
			return errors.New("extração incompleta")
		}
	}
	return nil
}

// Only retain MSI driver archives with a hash from the live catalog.
// Recheck the bytes in a fresh private staging directory on every use.
func cachedArchive(p Package, dir string) string {
	if !allowedZIP(p.URL) || p.Key == "bios" || !valid(p.Version) || len(p.SHA) != 64 || !shaPattern.MatchString(p.SHA) || !rx("^[a-z0-9]+$").MatchString(p.Key) {
		return ""
	}
	return filepath.Join(dir, p.Key+"-"+p.Version+"-"+p.SHA[:12]+".zip")
}
func reuseVerified(ctx context.Context, archive, target string, p Package, notify Notify) bool {
	if archive == "" {
		return false
	}
	st, err := os.Lstat(archive)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 2<<30 {
		return false
	}
	in, err := os.Open(archive)
	if err != nil {
		return false
	}
	defer in.Close()
	notify("A validar o ZIP guardado de " + p.Title)
	if err = copyChecked(ctx, in, target, p, func(string) {}); err != nil {
		notify("O ZIP guardado não foi validado. A pedir uma cópia à MSI.")
		return false
	}
	return true
}
func prepare(ctx context.Context, p Package, dir string, notify Notify) (string, error) {
	if p.Key == "bios" && !biosPath.MatchString(p.URL) || p.Key != "bios" && !allowedZIP(p.URL) {
		return "", errors.New("ficheiro fora do catálogo")
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Minute)
	defer cancel()
	work, err := os.MkdirTemp(dir, p.Key+"-"+p.Version+"-")
	if err != nil {
		return "", err
	}
	ok := false
	defer func() {
		if !ok {
			os.RemoveAll(work)
		}
	}()
	zipFile := filepath.Join(work, "MSI.zip")
	archive := cachedArchive(p, dir)
	reused := reuseVerified(ctx, archive, zipFile, p, notify)
	if !reused {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		resp, err := request(ctx, p.URL)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		if err = copyChecked(ctx, resp.Body, zipFile, p, notify); err != nil {
			return "", err
		}
	}
	notify("SHA-256 confirmado. A extrair " + p.Title + "…")
	root := filepath.Join(work, "MSI")
	if err = extract(ctx, zipFile, root, p.Key == "bios"); err != nil {
		return "", err
	}
	// Link without replacing an existing file. On non-NTFS volumes preserve
	// the original ZIP beside the freshly extracted directory.
	if p.Key == "bios" || reused || (archive != "" && os.Link(zipFile, archive) == nil) {
		os.Remove(zipFile)
	}
	ok = true
	return root, nil
}
func decodeINF(data []byte) string {
	if len(data) >= 2 && ((data[0] == 255 && data[1] == 254) || (data[0] == 254 && data[1] == 255)) {
		words := make([]uint16, 0, len(data)/2)
		big := data[0] == 254
		for i := 2; i+1 < len(data); i += 2 {
			x, y := data[i], data[i+1]
			if big {
				x, y = y, x
			}
			words = append(words, uint16(x)|uint16(y)<<8)
		}
		return string(utf16.Decode(words))
	}
	return strings.TrimPrefix(string(data), "\uFEFF")
}

var catName = regexp.MustCompile("(?i)^[a-z0-9_.-]+[.]cat$")

func infMatch(text string, r Row) (catalog string, score int) {
	class := ""
	for _, def := range definitions {
		if r.Key == def.Key {
			class = def.Class
		}
	}
	gpu := r.Key == "amd" || r.Key == "nvidia"
	if gpu {
		class = "Display"
	}
	if class == "" || !r.CanInstall || !valid(r.New) {
		return "", 0
	}
	inVer := false
	infClass := ""
	ver := ""
	cat := ""
	rank := 0
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimSpace(strings.SplitN(l, ";", 2)[0])
		if strings.HasPrefix(l, "[") {
			inVer = strings.EqualFold(l, "[Version]")
			continue
		}
		left, right, ok := strings.Cut(l, "=")
		if !ok {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(left))
		val := strings.Trim(strings.TrimSpace(right), "\"")
		if inVer {
			switch key {
			case "class":
				infClass = val
			case "driverver":
				_, v, _ := strings.Cut(val, ",")
				ver = strings.TrimSpace(v)
			case "catalogfile":
				if cat == "" {
					cat = val
				}
			case "catalogfile.ntamd64":
				cat = val
			}
			continue
		}
		// A complete hardware ID in the model field must match this device.
		parts := strings.Split(val, ",")
		if len(parts) < 2 {
			continue
		}
		id := strings.Trim(strings.TrimSpace(parts[1]), "\"")
		if containsID(r.Driver, id) && len(id) > rank {
			rank = len(id)
		}
	}
	versionOK := same(ver, r.New)
	if gpu {
		versionOK = valid(ver) && valid(r.Driver.Version) && cmp(ver, r.Driver.Version) > 0 && (r.Key != "nvidia" || same(nvMarketing(ver), r.New))
	}
	if !strings.EqualFold(infClass, class) || !versionOK || !catName.MatchString(cat) || rank == 0 {
		return "", 0
	}
	return cat, rank
}
func findINF(root string, r Row) (string, string, error) {
	best := 0
	var inf, cat string
	ambiguous := false
	err := filepath.WalkDir(root, func(p string, e os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.IsDir() || !strings.EqualFold(filepath.Ext(p), ".inf") {
			return nil
		}
		st, err := e.Info()
		if err != nil {
			return err
		}
		if !st.Mode().IsRegular() || st.Size() > 16<<20 {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		file, n := infMatch(decodeINF(data), r)
		if n == 0 {
			return nil
		}
		c := filepath.Join(filepath.Dir(p), file)
		s, err := os.Lstat(c)
		if err != nil || !s.Mode().IsRegular() {
			return nil
		}
		if n > best {
			inf = p
			cat = c
			best = n
			ambiguous = false
		} else if n == best {
			ambiguous = true
		}
		return nil
	})
	if err != nil {
		return "", "", err
	}
	if best == 0 || ambiguous {
		return "", "", errors.New("sem INF assinado inequívoco para este dispositivo e versão")
	}
	return inf, cat, nil
}
