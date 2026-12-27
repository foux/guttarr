package files

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// ComicInfo represents the ComicRack ComicInfo.xml v2.0 schema embedded in CBZ archives.
type ComicInfo struct {
	XMLName   xml.Name `xml:"ComicInfo"`
	Title     string   `xml:"Title,omitempty"`
	Series    string   `xml:"Series,omitempty"`
	Number    string   `xml:"Number,omitempty"`
	Summary   string   `xml:"Summary,omitempty"`
	Notes     string   `xml:"Notes,omitempty"`
	Year      int      `xml:"Year,omitempty"`
	Month     int      `xml:"Month,omitempty"`
	Day       int      `xml:"Day,omitempty"`
	Writer    string   `xml:"Writer,omitempty"`
	Penciller string   `xml:"Penciller,omitempty"`
	Publisher string   `xml:"Publisher,omitempty"`
	Web       string   `xml:"Web,omitempty"`
	GTIN      string   `xml:"GTIN,omitempty"`
}

// ComputeMetadataHash produces a deterministic SHA-256 hex digest of a ComicInfo struct.
func ComputeMetadataHash(info ComicInfo) string {
	data, _ := xml.Marshal(info)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// ParseYMD extracts Year, Month, Day from ISO-like dates ("1994-11-07" or "1994").
func ParseYMD(dateStr string) (year, month, day int) {
	parts := strings.Split(strings.TrimSpace(dateStr), "-")
	if len(parts) >= 1 {
		year, _ = strconv.Atoi(parts[0])
	}
	if len(parts) >= 2 {
		month, _ = strconv.Atoi(parts[1])
	}
	if len(parts) >= 3 {
		day, _ = strconv.Atoi(parts[2])
	}
	return year, month, day
}

// ReadComicInfoFromCBZ reads and parses ComicInfo.xml from an existing CBZ archive.
func ReadComicInfoFromCBZ(cbzPath string) (*ComicInfo, error) {
	r, err := zip.OpenReader(cbzPath)
	if err != nil {
		return nil, fmt.Errorf("open cbz: %w", err)
	}
	defer func() { _ = r.Close() }()

	for _, f := range r.File {
		if strings.EqualFold(filepath.Base(f.Name), "ComicInfo.xml") {
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			defer func() { _ = rc.Close() }()

			var info ComicInfo
			if err := xml.NewDecoder(rc).Decode(&info); err != nil {
				return nil, fmt.Errorf("decode ComicInfo.xml: %w", err)
			}
			return &info, nil
		}
	}

	return nil, os.ErrNotExist
}

// EmbedComicInfoInCBZ atomically writes ComicInfo.xml into a CBZ archive by creating
// a new temporary archive and replacing cbzPath via os.Rename.
// Because os.Rename swaps the directory entry to a brand-new inode, any existing
// hardlink (such as a torrent seed) is NEVER mutated in-place.
func EmbedComicInfoInCBZ(cbzPath string, info ComicInfo) error {
	src, err := zip.OpenReader(cbzPath)
	if err != nil {
		return fmt.Errorf("open source cbz: %w", err)
	}

	dir := filepath.Dir(cbzPath)
	tmpFile, err := os.CreateTemp(dir, ".guttarr-cbz-*.tmp")
	if err != nil {
		_ = src.Close()
		return fmt.Errorf("create temp cbz: %w", err)
	}
	tmpPath := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	zw := zip.NewWriter(tmpFile)

	// Copy all existing entries except any previous ComicInfo.xml.
	for _, f := range src.File {
		if strings.EqualFold(filepath.Base(f.Name), "ComicInfo.xml") {
			continue
		}
		if err := copyZipEntry(zw, f); err != nil {
			_ = zw.Close()
			_ = tmpFile.Close()
			_ = src.Close()
			return err
		}
	}
	_ = src.Close()

	// Write fresh ComicInfo.xml.
	xmlBytes, err := xml.MarshalIndent(info, "", "  ")
	if err != nil {
		_ = zw.Close()
		_ = tmpFile.Close()
		return fmt.Errorf("marshal ComicInfo.xml: %w", err)
	}
	w, err := zw.Create("ComicInfo.xml")
	if err != nil {
		_ = zw.Close()
		_ = tmpFile.Close()
		return err
	}
	if _, err := w.Write([]byte(xml.Header)); err != nil {
		_ = zw.Close()
		_ = tmpFile.Close()
		return err
	}
	if _, err := w.Write(xmlBytes); err != nil {
		_ = zw.Close()
		_ = tmpFile.Close()
		return err
	}

	if err := zw.Close(); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}

	// Preserve readable permissions (0644) and atomically swap directory entry.
	_ = os.Chmod(tmpPath, 0o644)
	if err := os.Rename(tmpPath, cbzPath); err != nil {
		return fmt.Errorf("replace cbz atomically: %w", err)
	}
	cleanup = false
	return nil
}

func copyZipEntry(zw *zip.Writer, f *zip.File) error {
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()

	header := f.FileHeader
	w, err := zw.CreateHeader(&header)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, rc)
	return err
}
