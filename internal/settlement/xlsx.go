package settlement

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"
)

const MaxFileSize = 16 << 20
const maxUnpackedSize = 64 << 20

type excelBook struct {
	files     map[string]*zip.File
	sheets    map[string]string
	strings   []string
	date1904  bool
	textBytes int
	progress  func(string, int)
}

type excelText struct {
	Text string `xml:"t"`
	Runs []struct {
		Text string `xml:"t"`
	} `xml:"r"`
}

func (v excelText) value() string {
	if len(v.Runs) == 0 {
		return v.Text
	}
	var s strings.Builder
	s.WriteString(v.Text)
	for _, r := range v.Runs {
		s.WriteString(r.Text)
	}
	return s.String()
}

func loadExcel(data []byte) (*excelBook, error) {
	if len(data) > MaxFileSize {
		return nil, errors.New("文件超过 16 MiB")
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, errors.New("无法打开 Excel 文件，请上传 TikTok 导出的 .xlsx 账单")
	}
	b := &excelBook{files: map[string]*zip.File{}, sheets: map[string]string{}}
	var size uint64
	if len(z.File) > 2048 {
		return nil, errors.New("Excel 文件包含过多条目")
	}
	for _, f := range z.File {
		if f.UncompressedSize64 > maxUnpackedSize-size {
			return nil, errors.New("Excel 解压后超过 64 MiB")
		}
		size += f.UncompressedSize64
		if _, exists := b.files[f.Name]; exists {
			return nil, errors.New("Excel 包含重复文件")
		}
		b.files[f.Name] = f
	}
	var book struct {
		Properties struct {
			Date1904 bool `xml:"date1904,attr"`
		} `xml:"workbookPr"`
		Sheets []struct {
			Name string `xml:"name,attr"`
			ID   string `xml:"id,attr"`
		} `xml:"sheets>sheet"`
	}
	if err := b.readXML("xl/workbook.xml", &book); err != nil {
		return nil, err
	}
	b.date1904 = book.Properties.Date1904
	var links struct {
		Rel []struct {
			ID     string `xml:"Id,attr"`
			Target string `xml:"Target,attr"`
			Type   string `xml:"Type,attr"`
			Mode   string `xml:"TargetMode,attr"`
		} `xml:"Relationship"`
	}
	if err := b.readXML("xl/_rels/workbook.xml.rels", &links); err != nil {
		return nil, err
	}
	names := map[string]string{}
	for _, link := range links.Rel {
		if link.Mode == "External" {
			continue
		}
		target := path.Join("xl", link.Target)
		if strings.HasPrefix(link.Target, "/") {
			target = path.Clean(strings.TrimPrefix(link.Target, "/"))
		}
		if !strings.HasPrefix(target, "xl/") {
			continue
		}
		if strings.HasSuffix(link.Type, "/worksheet") {
			names[link.ID] = target
		}
		if strings.HasSuffix(link.Type, "/sharedStrings") {
			var stringsFile struct {
				Items []excelText `xml:"si"`
			}
			if err := b.readXML(target, &stringsFile); err != nil {
				return nil, err
			}
			for _, item := range stringsFile.Items {
				b.strings = append(b.strings, item.value())
			}
		}
	}
	for _, sheet := range book.Sheets {
		if _, exists := b.sheets[sheet.Name]; exists {
			return nil, fmt.Errorf("工作表名称重复：%s", sheet.Name)
		}
		b.sheets[sheet.Name] = names[sheet.ID]
	}
	return b, nil
}

func (b *excelBook) open(name string) (io.ReadCloser, error) {
	f := b.files[name]
	if f == nil {
		return nil, fmt.Errorf("Excel 缺少文件 %s", name)
	}
	return f.Open()
}
func (b *excelBook) readXML(name string, v any) error {
	r, err := b.open(name)
	if err != nil {
		return err
	}
	defer r.Close()
	return xml.NewDecoder(r).Decode(v)
}

type excelCell struct {
	Ref     string    `xml:"r,attr"`
	Type    string    `xml:"t,attr"`
	Value   string    `xml:"v"`
	Inline  excelText `xml:"is"`
	Formula *string   `xml:"f"`
}

func (b *excelBook) cellText(cell excelCell) (string, error) {
	if cell.Formula != nil {
		return "", errors.New("账单含公式，请上传平台导出的原始文件")
	}
	switch cell.Type {
	case "s":
		idx, err := strconv.Atoi(cell.Value)
		if err != nil || idx < 0 || idx >= len(b.strings) {
			return "", errors.New("文本索引无效")
		}
		return b.strings[idx], nil
	case "inlineStr":
		return cell.Inline.value(), nil
	case "", "n", "str", "d":
		return cell.Value, nil
	default:
		return "", fmt.Errorf("不支持的单元格类型 %q", cell.Type)
	}
}

// TikTok exports sometimes claim that a sheet has only two rows in its
// dimension. Read the actual sheetData cells, including gaps in cell addresses.
func (b *excelBook) rows(name string, fn func(int, []string) error) error {
	target := b.sheets[name]
	if target == "" {
		return fmt.Errorf("缺少工作表「%s」", name)
	}
	r, err := b.open(target)
	if err != nil {
		return err
	}
	defer r.Close()
	d := xml.NewDecoder(r)
	inData := false
	previous := 0
	for {
		token, err := d.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%s：%w", name, err)
		}
		if end, ok := token.(xml.EndElement); ok && end.Name.Local == "sheetData" {
			inData = false
		}
		start, ok := token.(xml.StartElement)
		if !ok {
			continue
		}
		if start.Name.Local == "sheetData" {
			inData = true
			continue
		}
		if !inData || start.Name.Local != "row" {
			continue
		}
		var row struct {
			Num   int         `xml:"r,attr"`
			Cells []excelCell `xml:"c"`
		}
		if err := d.DecodeElement(&row, &start); err != nil {
			return err
		}
		if row.Num == 0 {
			row.Num = previous + 1
		}
		if row.Num <= previous || row.Num > 1048576 {
			return fmt.Errorf("%s：行号无效", name)
		}
		previous = row.Num
		var values []string
		nonempty := false
		for _, c := range row.Cells {
			text, err := b.cellText(c)
			if err != nil {
				return fmt.Errorf("%s %s：%w", name, c.Ref, err)
			}
			col := len(values)
			if c.Ref != "" {
				n := 0
				for _, ch := range c.Ref {
					if ch < 'A' || ch > 'Z' {
						break
					}
					n = n*26 + int(ch-'A'+1)
					if n > 256 {
						return fmt.Errorf("%s %s：账单列数超过限制", name, c.Ref)
					}
				}
				col = n - 1
			}
			if col < len(values) || col > 255 {
				return fmt.Errorf("%s %s：单元格位置无效", name, c.Ref)
			}
			for len(values) <= col {
				values = append(values, "")
			}
			values[col] = strings.TrimSpace(text)
			nonempty = nonempty || values[col] != ""
			b.textBytes += len(text)
			if b.textBytes > maxUnpackedSize {
				return errors.New("Excel 有效文本超过 64 MiB")
			}
		}
		if nonempty {
			if err := fn(row.Num, values); err != nil {
				return fmt.Errorf("「%s」第 %d 行：%w", name, row.Num, err)
			}
		}
	}
}
