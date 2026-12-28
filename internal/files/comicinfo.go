package files

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const (
	comicInfoNSXSI = "http://www.w3.org/2001/XMLSchema-instance"
	comicInfoNSXSD = "http://www.w3.org/2001/XMLSchema"
)

// ComicRating is a decimal rating constrained to [0, 5] with up to 2 decimal places per Anansi XSD.
type ComicRating float64

// MarshalXML omits non-positive ratings and formats values cleanly within [0, 5].
func (r ComicRating) MarshalXML(e *xml.Encoder, start xml.StartElement) error {
	if r <= 0 || math.IsNaN(float64(r)) || math.IsInf(float64(r), 0) {
		return nil
	}
	v := float64(r)
	if v > 5 {
		v = 5
	}
	v = math.Round(v*100) / 100
	return e.EncodeElement(strconv.FormatFloat(v, 'f', -1, 64), start)
}

// UnmarshalXML parses a decimal CommunityRating value.
func (r *ComicRating) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	var raw string
	if err := d.DecodeElement(&raw, &start); err != nil {
		return err
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		*r = 0
		return nil
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return err
	}
	*r = ComicRating(v)
	return nil
}

// ComicPages wraps the <Page> entries inside <Pages> per Anansi ArrayOfComicPageInfo.
type ComicPages struct {
	Pages []ComicPageInfo `xml:"Page" json:"pages"`
}

// ComicPageInfo describes a single page entry inside a CBZ archive per Anansi ComicPageInfo.
type ComicPageInfo struct {
	Image       int    `xml:"Image,attr" json:"image"`
	Type        string `xml:"Type,attr,omitempty" json:"type,omitempty"`
	DoublePage  bool   `xml:"DoublePage,attr,omitempty" json:"double_page,omitempty"`
	ImageSize   int64  `xml:"ImageSize,attr,omitempty" json:"image_size,omitempty"`
	Key         string `xml:"Key,attr,omitempty" json:"key,omitempty"`
	Bookmark    string `xml:"Bookmark,attr,omitempty" json:"bookmark,omitempty"`
	ImageWidth  int    `xml:"ImageWidth,attr,omitempty" json:"image_width,omitempty"`
	ImageHeight int    `xml:"ImageHeight,attr,omitempty" json:"image_height,omitempty"`
}

// ComicInfo represents the full Anansi ComicInfo.xml v2.0 / v2.1 XSD schema
// in exact xs:sequence element order.
type ComicInfo struct {
	XMLName             xml.Name    `xml:"ComicInfo" json:"-"`
	XmlnsXSI            string      `xml:"xmlns:xsi,attr,omitempty" json:"-"`
	XmlnsXSD            string      `xml:"xmlns:xsd,attr,omitempty" json:"-"`
	Title               string      `xml:"Title,omitempty" json:"title,omitempty"`
	Series              string      `xml:"Series,omitempty" json:"series,omitempty"`
	Number              string      `xml:"Number,omitempty" json:"number,omitempty"`
	Count               int         `xml:"Count,omitempty" json:"count,omitempty"`
	Volume              int         `xml:"Volume,omitempty" json:"volume,omitempty"`
	AlternateSeries     string      `xml:"AlternateSeries,omitempty" json:"alternate_series,omitempty"`
	AlternateNumber     string      `xml:"AlternateNumber,omitempty" json:"alternate_number,omitempty"`
	AlternateCount      int         `xml:"AlternateCount,omitempty" json:"alternate_count,omitempty"`
	Summary             string      `xml:"Summary,omitempty" json:"summary,omitempty"`
	Notes               string      `xml:"Notes,omitempty" json:"notes,omitempty"`
	Year                int         `xml:"Year,omitempty" json:"year,omitempty"`
	Month               int         `xml:"Month,omitempty" json:"month,omitempty"`
	Day                 int         `xml:"Day,omitempty" json:"day,omitempty"`
	Writer              string      `xml:"Writer,omitempty" json:"writer,omitempty"`
	Penciller           string      `xml:"Penciller,omitempty" json:"penciller,omitempty"`
	Inker               string      `xml:"Inker,omitempty" json:"inker,omitempty"`
	Colorist            string      `xml:"Colorist,omitempty" json:"colorist,omitempty"`
	Letterer            string      `xml:"Letterer,omitempty" json:"letterer,omitempty"`
	CoverArtist         string      `xml:"CoverArtist,omitempty" json:"cover_artist,omitempty"`
	Editor              string      `xml:"Editor,omitempty" json:"editor,omitempty"`
	Translator          string      `xml:"Translator,omitempty" json:"translator,omitempty"`
	Publisher           string      `xml:"Publisher,omitempty" json:"publisher,omitempty"`
	Imprint             string      `xml:"Imprint,omitempty" json:"imprint,omitempty"`
	Genre               string      `xml:"Genre,omitempty" json:"genre,omitempty"`
	Tags                string      `xml:"Tags,omitempty" json:"tags,omitempty"`
	Web                 string      `xml:"Web,omitempty" json:"web,omitempty"`
	PageCount           int         `xml:"PageCount,omitempty" json:"page_count,omitempty"`
	LanguageISO         string      `xml:"LanguageISO,omitempty" json:"language_iso,omitempty"`
	Format              string      `xml:"Format,omitempty" json:"format,omitempty"`
	BlackAndWhite       string      `xml:"BlackAndWhite,omitempty" json:"black_and_white,omitempty"`
	Manga               string      `xml:"Manga,omitempty" json:"manga,omitempty"`
	Characters          string      `xml:"Characters,omitempty" json:"characters,omitempty"`
	Teams               string      `xml:"Teams,omitempty" json:"teams,omitempty"`
	Locations           string      `xml:"Locations,omitempty" json:"locations,omitempty"`
	ScanInformation     string      `xml:"ScanInformation,omitempty" json:"scan_information,omitempty"`
	StoryArc            string      `xml:"StoryArc,omitempty" json:"story_arc,omitempty"`
	StoryArcNumber      string      `xml:"StoryArcNumber,omitempty" json:"story_arc_number,omitempty"`
	SeriesGroup         string      `xml:"SeriesGroup,omitempty" json:"series_group,omitempty"`
	AgeRating           string      `xml:"AgeRating,omitempty" json:"age_rating,omitempty"`
	Pages               *ComicPages `xml:"Pages,omitempty" json:"pages,omitempty"`
	CommunityRating     ComicRating `xml:"CommunityRating,omitempty" json:"community_rating,omitempty"`
	MainCharacterOrTeam string      `xml:"MainCharacterOrTeam,omitempty" json:"main_character_or_team,omitempty"`
	Review              string      `xml:"Review,omitempty" json:"review,omitempty"`
	GTIN                string      `xml:"GTIN,omitempty" json:"gtin,omitempty"`
}

// ComputeMetadataHash produces a deterministic SHA-256 hex digest of the database-backed
// ComicInfo metadata fields (excluding CBZ-derived PageCount and Pages) plus the includePages flag
// so PreviewRename can detect outdated archives without opening every CBZ on disk.
func ComputeMetadataHash(info ComicInfo, includePages ...bool) string {
	canonical := info
	canonical.XmlnsXSI = ""
	canonical.XmlnsXSD = ""
	canonical.PageCount = 0
	canonical.Pages = nil

	data, _ := xml.Marshal(canonical)
	h := sha256.New()
	_, _ = h.Write(data)
	if len(includePages) > 0 && includePages[0] {
		_, _ = h.Write([]byte("|pages=1"))
	} else {
		_, _ = h.Write([]byte("|pages=0"))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// MarshalComicInfoXML serializes a ComicInfo struct into indented UTF-8 XML with standard XSD namespaces.
func MarshalComicInfoXML(info ComicInfo) ([]byte, error) {
	out := info
	if out.XmlnsXSI == "" {
		out.XmlnsXSI = comicInfoNSXSI
	}
	if out.XmlnsXSD == "" {
		out.XmlnsXSD = comicInfoNSXSD
	}
	xmlBytes, err := xml.MarshalIndent(out, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal ComicInfo.xml: %w", err)
	}
	buf := make([]byte, 0, len(xml.Header)+len(xmlBytes)+1)
	buf = append(buf, []byte(xml.Header)...)
	buf = append(buf, xmlBytes...)
	buf = append(buf, '\n')
	return buf, nil
}

// MapIssueTypeToFormat converts Guttarr issue_type values to Anansi ComicInfo Format strings.
func MapIssueTypeToFormat(issueType string) string {
	switch strings.ToLower(strings.TrimSpace(issueType)) {
	case "special":
		return "Special"
	case "omnibus":
		return "Omnibus"
	case "oneshot":
		return "One-Shot"
	default:
		return ""
	}
}

// MapMediaTypeToManga converts Guttarr media_type to the Anansi ComicInfo Manga enum.
func MapMediaTypeToManga(mediaType string) string {
	if strings.EqualFold(strings.TrimSpace(mediaType), "manga") {
		return "YesAndRightToLeft"
	}
	return "No"
}

// ResolveLanguageISO resolves the effective ISO 639-1 language code from series override,
// provider default, and built-in provider fallback.
func ResolveLanguageISO(seriesLang, providerDefaultLang, provider string) string {
	if s := strings.ToLower(strings.TrimSpace(seriesLang)); s != "" {
		return s
	}
	if p := strings.ToLower(strings.TrimSpace(providerDefaultLang)); p != "" {
		return p
	}
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "bedetheque":
		return "fr"
	case "comicvine":
		return "en"
	default:
		return ""
	}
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

// InspectCBZPages counts image entries in a CBZ archive (ignoring __MACOSX and hidden entries)
// sorted in natural reading order. When includeDetails is true, it also inspects each image's
// uncompressed size, dimensions (PNG/JPEG/GIF/WebP), FrontCover type, and DoublePage heuristic.
func InspectCBZPages(cbzPath string, includeDetails bool) (int, []ComicPageInfo, error) {
	r, err := zip.OpenReader(cbzPath)
	if err != nil {
		return 0, nil, fmt.Errorf("open cbz: %w", err)
	}
	defer func() { _ = r.Close() }()

	imgFiles := make([]*zip.File, 0, len(r.File))
	for _, f := range r.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if isImageZipEntry(f.Name) {
			imgFiles = append(imgFiles, f)
		}
	}

	sort.Slice(imgFiles, func(i, j int) bool {
		return naturalLess(imgFiles[i].Name, imgFiles[j].Name)
	})

	if !includeDetails {
		return len(imgFiles), nil, nil
	}

	pages := make([]ComicPageInfo, 0, len(imgFiles))
	for idx, f := range imgFiles {
		pi := ComicPageInfo{
			Image:     idx,
			ImageSize: int64(f.UncompressedSize64),
		}
		if idx == 0 {
			pi.Type = "FrontCover"
		}
		if w, h := readZipImageDimensions(f); w > 0 && h > 0 {
			pi.ImageWidth = w
			pi.ImageHeight = h
			if idx > 0 && w > h {
				pi.DoublePage = true
			}
		}
		pages = append(pages, pi)
	}
	return len(imgFiles), pages, nil
}

func isImageZipEntry(name string) bool {
	cleaned := strings.ReplaceAll(name, "\\", "/")
	for _, seg := range strings.Split(cleaned, "/") {
		if seg == "__MACOSX" || strings.HasPrefix(seg, ".") {
			return false
		}
	}
	switch strings.ToLower(filepath.Ext(cleaned)) {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".bmp", ".avif":
		return true
	default:
		return false
	}
}

func readZipImageDimensions(f *zip.File) (int, int) {
	rc, err := f.Open()
	if err != nil {
		return 0, 0
	}
	defer func() { _ = rc.Close() }()

	// Read up to 64 KiB header chunk for fast image config decoding (JPEG/PNG/GIF/WebP).
	var headerBuf bytes.Buffer
	_, _ = io.CopyN(&headerBuf, rc, 64*1024)
	data := headerBuf.Bytes()

	if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil && cfg.Width > 0 && cfg.Height > 0 {
		return cfg.Width, cfg.Height
	}
	if w, h, ok := parseWebPDimensions(data); ok {
		return w, h
	}
	return 0, 0
}

// parseWebPDimensions extracts width & height from VP8, VP8L, and VP8X WebP headers without external deps.
func parseWebPDimensions(b []byte) (int, int, bool) {
	if len(b) < 30 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WEBP" {
		return 0, 0, false
	}
	chunk := string(b[12:16])
	switch chunk {
	case "VP8X":
		if len(b) < 30 {
			return 0, 0, false
		}
		w := 1 + int(b[24]) | int(b[25])<<8 | int(b[26])<<16
		h := 1 + int(b[27]) | int(b[28])<<8 | int(b[29])<<16
		return w, h, w > 0 && h > 0
	case "VP8L":
		if len(b) < 25 || b[20] != 0x2f {
			return 0, 0, false
		}
		bits := binary.LittleEndian.Uint32(b[21:25])
		w := int(bits&0x3fff) + 1
		h := int((bits>>14)&0x3fff) + 1
		return w, h, w > 0 && h > 0
	case "VP8 ":
		if len(b) < 30 || b[23] != 0x9d || b[24] != 0x01 || b[25] != 0x2a {
			return 0, 0, false
		}
		w := int(binary.LittleEndian.Uint16(b[26:28]) & 0x3fff)
		h := int(binary.LittleEndian.Uint16(b[28:30]) & 0x3fff)
		return w, h, w > 0 && h > 0
	}
	return 0, 0, false
}

// naturalLess compares strings so numeric runs sort numerically ("page2.png" < "page10.png").
func naturalLess(a, b string) bool {
	la, lb := strings.ToLower(a), strings.ToLower(b)
	ia, ib := 0, 0
	for ia < len(la) && ib < len(lb) {
		ca, cb := la[ia], lb[ib]
		if isASCIIDigit(ca) && isASCIIDigit(cb) {
			ja := ia
			for ja < len(la) && isASCIIDigit(la[ja]) {
				ja++
			}
			jb := ib
			for jb < len(lb) && isASCIIDigit(lb[jb]) {
				jb++
			}
			na := strings.TrimLeft(la[ia:ja], "0")
			nb := strings.TrimLeft(lb[ib:jb], "0")
			if len(na) != len(nb) {
				return len(na) < len(nb)
			}
			if na != nb {
				return na < nb
			}
			if ja-ia != jb-ib {
				return ja-ia < jb-ib
			}
			ia, ib = ja, jb
			continue
		}
		if ca != cb {
			return ca < cb
		}
		ia++
		ib++
	}
	return len(la) < len(lb)
}

func isASCIIDigit(c byte) bool {
	return c >= '0' && c <= '9'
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
	if fi, err := os.Lstat(cbzPath); err != nil {
		return fmt.Errorf("stat source cbz: %w", err)
	} else if !fi.Mode().IsRegular() {
		return fmt.Errorf("refusing to modify non-regular file or symlink: %s", filepath.Base(cbzPath))
	}

	src, err := zip.OpenReader(cbzPath)
	if err != nil {
		return fmt.Errorf("open source cbz: %w", err)
	}
	keptEntries := 0
	for _, f := range src.File {
		if !strings.EqualFold(filepath.Base(f.Name), "ComicInfo.xml") {
			keptEntries++
		}
	}
	if keptEntries+1 > MaxArchiveEntries {
		_ = src.Close()
		return fmt.Errorf("%w: entry count including ComicInfo.xml (%d) exceeds limit %d", ErrArchiveQuota, keptEntries+1, MaxArchiveEntries)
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

	// Copy all existing entries except any previous ComicInfo.xml while enforcing decompression quotas.
	var totalBytes int64
	for _, f := range src.File {
		if strings.EqualFold(filepath.Base(f.Name), "ComicInfo.xml") {
			continue
		}
		written, err := copyZipEntryWithQuota(zw, f, MaxArchiveEntryBytes, MaxArchiveTotalBytes-totalBytes)
		if err != nil {
			_ = zw.Close()
			_ = tmpFile.Close()
			_ = src.Close()
			return err
		}
		totalBytes += written
	}
	_ = src.Close()

	// Write fresh ComicInfo.xml.
	xmlBytes, err := MarshalComicInfoXML(info)
	if err != nil {
		_ = zw.Close()
		_ = tmpFile.Close()
		return err
	}
	w, err := zw.Create("ComicInfo.xml")
	if err != nil {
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

func copyZipEntryWithQuota(zw *zip.Writer, f *zip.File, maxEntry, remainingTotal int64) (int64, error) {
	if remainingTotal < 0 {
		return 0, fmt.Errorf("%w: total size limit %d bytes exceeded", ErrArchiveQuota, MaxArchiveTotalBytes)
	}
	if int64(f.UncompressedSize64) > maxEntry {
		return 0, fmt.Errorf("%w: entry %s size %d exceeds limit %d bytes", ErrArchiveQuota, f.Name, f.UncompressedSize64, maxEntry)
	}
	rc, err := f.Open()
	if err != nil {
		return 0, err
	}
	defer func() { _ = rc.Close() }()

	header := f.FileHeader
	w, err := zw.CreateHeader(&header)
	if err != nil {
		return 0, err
	}
	limit := min(maxEntry, remainingTotal)
	n, err := io.Copy(w, io.LimitReader(rc, limit+1))
	if err != nil {
		return n, err
	}
	if n > limit {
		return n, fmt.Errorf("%w: decompression limit exceeded for %s", ErrArchiveQuota, f.Name)
	}
	return n, nil
}
