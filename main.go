package main

import (
	"archive/zip"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/beevik/etree"

	"github.com/fatih/color"
	_ "github.com/go-sql-driver/mysql"
)

const (

	//serverAddr = "192.168.0.105:1111"
	//wordconvPath = `C:\Program Files\Microsoft Office\root\Office16\wordconv.exe`
	serverAddr    = "192.168.0.2:1111"
	wordconvPath  = `C:\Program Files (x86)\Microsoft Office\root\Office16\wordconv.exe` //Прод
	imagesWebPath = `C:\Server\Data\htdocs\layouts`
)

// Настройки базы данных
//db, err := sql.Open("mysql", "pluser:T4A3w64aEmA6HR2h@(127.0.0.1:3306)/promlaser?parseTime=true") на проде

const (
	dbUser = "pluser"
	dbPass = "T4A3w64aEmA6HR2h"
	dbHost = "127.0.1.14"
	dbPort = "3306"
	dbName = "promlaser"
)

/*const (
	dbUser = "pluser"
	dbPass = "T4A3w64aEmA6HR2h"
	dbHost = "127.0.0.1"
	dbPort = "3306"
	dbName = "promlaser"
)*/

const (
	fileTypeSummary = "summary" // сводный
	fileTypeLayout  = "layout"  // раскладка
)

var db *sql.DB

type myResponse map[string]string

type file struct {
	idlayoutsFile int
	name          string
	path          string
	parsed        string
	mainFile      string
	fileType      string
	parsePath     string
	ext           string
	unzipPath     string
	docType       string // ← "summary" или "layout"
}

// ─── Сводный файл ──────────────────────────────────────────────

type SummaryHeader struct {
	OrderName    string
	Date         string
	Machine      string
	TotalSheets  int
	TotalNesting int
	PartsPlaced  int
	PartsOrdered int
	TotalTime    string
	Efficiency   string
}

type SummaryNestingRow struct {
	Number     int
	SizeX      float64
	SizeY      float64
	Material   string
	Thickness  float64
	Efficiency float64
	TimeOne    string
	TimeTotal  string
	Qty        int
}

type SummaryDetailRow struct {
	Number    int
	FileName  string
	Material  string
	Thickness float64
	QtyNeeded int
	QtyPlaced int
	CutLength float64
	Piercings int
	Area      float64
	SizeX     float64
	SizeY     float64
}

type SummaryMaterialRow struct {
	Material  string
	Thickness float64
	SizeX     float64
	SizeY     float64
	SheetQty  int
}

type SummaryDoc struct {
	Header    SummaryHeader
	Nestings  []SummaryNestingRow
	Details   []SummaryDetailRow
	Materials []SummaryMaterialRow
}

// ─── Файл раскладки ────────────────────────────────────────────

type LayoutHeader struct {
	NestingName    string
	NestingNum     int
	NestingTotal   int
	Date           string
	Material       string
	Thickness      float64
	SizeX          float64
	SizeY          float64
	UsedSizeX      float64
	UsedSizeY      float64
	SheetQty       int
	FillTime       string
	PartsQty       int
	WeightParts    float64
	WeightSheet    float64
	WeightSkeleton float64
	Efficiency     float64
	Machine        string
	Laser          string
}

type LayoutPartRow struct {
	Number      int
	FileName    string
	Weight      float64
	Perimeter   float64
	Area        float64
	Qty         int
	CuttingTime string
}

type LayoutDoc struct {
	Header LayoutHeader
	Parts  []LayoutPartRow
}

func SendResponse(w http.ResponseWriter, r myResponse) {
	jsonResp, err := json.Marshal(r)
	if err != nil {
		color.Red("Ошибка сериализации JSON: %s", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}

	_, err = w.Write(jsonResp)
	if err != nil {
		color.Red("Ошибка отправки ответа: %s", err)
	}

	color.Cyan("JSON отправлен")
}

func dumpSummaryDoc(doc *SummaryDoc) {
	color.Cyan("===== SUMMARY HEADER =====")
	fmt.Printf("OrderName:    %s\n", doc.Header.OrderName)
	fmt.Printf("Date:         %s\n", doc.Header.Date)
	fmt.Printf("Machine:      %s\n", doc.Header.Machine)
	fmt.Printf("TotalSheets:  %d\n", doc.Header.TotalSheets)
	fmt.Printf("TotalNesting: %d\n", doc.Header.TotalNesting)
	fmt.Printf("PartsPlaced:  %d\n", doc.Header.PartsPlaced)
	fmt.Printf("PartsOrdered: %d\n", doc.Header.PartsOrdered)
	fmt.Printf("TotalTime:    %s\n", doc.Header.TotalTime)
	fmt.Printf("Efficiency:   %s\n", doc.Header.Efficiency)

	color.Cyan("===== SUMMARY NESTINGS (%d) =====", len(doc.Nestings))
	for i, n := range doc.Nestings {
		if i >= 5 {
			break
		}
		fmt.Printf("[%d] %+v\n", i, n)
	}

	color.Cyan("===== SUMMARY DETAILS (%d) =====", len(doc.Details))
	for i, d := range doc.Details {
		if i >= 10 {
			break
		}
		fmt.Printf("[%d] Number=%d | FileName=%s | Material=%s | T=%.3f | Need=%d | Placed=%d | Cut=%.3f | Piercings=%d | Area=%.3f | X=%.3f | Y=%.3f\n",
			i, d.Number, d.FileName, d.Material, d.Thickness, d.QtyNeeded, d.QtyPlaced, d.CutLength, d.Piercings, d.Area, d.SizeX, d.SizeY)
	}

	color.Cyan("===== SUMMARY MATERIALS (%d) =====", len(doc.Materials))
	for i, m := range doc.Materials {
		if i >= 10 {
			break
		}
		fmt.Printf("[%d] %+v\n", i, m)
	}
}

func dumpLayoutDoc(doc *LayoutDoc) {
	color.Green("===== LAYOUT HEADER =====")
	fmt.Printf("NestingName:    %s\n", doc.Header.NestingName)
	fmt.Printf("NestingNum:     %d\n", doc.Header.NestingNum)
	fmt.Printf("NestingTotal:   %d\n", doc.Header.NestingTotal)
	fmt.Printf("Date:           %s\n", doc.Header.Date)
	fmt.Printf("Material:       %s\n", doc.Header.Material)
	fmt.Printf("Thickness:      %.3f\n", doc.Header.Thickness)
	fmt.Printf("SizeX:          %.3f\n", doc.Header.SizeX)
	fmt.Printf("SizeY:          %.3f\n", doc.Header.SizeY)
	fmt.Printf("UsedSizeX:      %.3f\n", doc.Header.UsedSizeX)
	fmt.Printf("UsedSizeY:      %.3f\n", doc.Header.UsedSizeY)
	fmt.Printf("SheetQty:       %d\n", doc.Header.SheetQty)
	fmt.Printf("FillTime:       %s\n", doc.Header.FillTime)
	fmt.Printf("PartsQty:       %d\n", doc.Header.PartsQty)
	fmt.Printf("WeightParts:    %.3f\n", doc.Header.WeightParts)
	fmt.Printf("WeightSheet:    %.3f\n", doc.Header.WeightSheet)
	fmt.Printf("WeightSkeleton: %.3f\n", doc.Header.WeightSkeleton)
	fmt.Printf("Efficiency:     %.3f\n", doc.Header.Efficiency)
	fmt.Printf("Machine:        %s\n", doc.Header.Machine)
	fmt.Printf("Laser:          %s\n", doc.Header.Laser)

	color.Green("===== LAYOUT PARTS (%d) =====", len(doc.Parts))
	for i, p := range doc.Parts {
		if i >= 15 {
			break
		}
		fmt.Printf("[%d] Number=%d | FileName=%s | Weight=%.3f | Perimeter=%.3f | Area=%.3f | Qty=%d | Time=%s\n",
			i, p.Number, p.FileName, p.Weight, p.Perimeter, p.Area, p.Qty, p.CuttingTime)
	}
}

func dumpLayoutMatches(layout *LayoutDoc, summaryDetails []SummaryDetailRow) {
	idx := make(map[string]SummaryDetailRow, len(summaryDetails))
	for _, d := range summaryDetails {
		idx[d.FileName] = d
	}

	color.Magenta("===== MATCH LAYOUT -> SUMMARY =====")
	for i, p := range layout.Parts {
		if i >= 20 {
			break
		}

		if d, ok := idx[p.FileName]; ok {
			fmt.Printf("[OK] %s -> Need=%d Placed=%d X=%.3f Y=%.3f Cut=%.3f Piercings=%d\n",
				p.FileName, d.QtyNeeded, d.QtyPlaced, d.SizeX, d.SizeY, d.CutLength, d.Piercings)
		} else {
			fmt.Printf("[MISS] %s\n", p.FileName)
		}
	}
}

func tagIs(tag, name string) bool {
	return tag == name || strings.HasSuffix(tag, ":"+name)
}

func findElementsByLocalName(el *etree.Element, name string) []*etree.Element {
	var result []*etree.Element

	var walk func(*etree.Element)
	walk = func(cur *etree.Element) {
		if cur == nil {
			return
		}
		if tagIs(cur.Tag, name) {
			result = append(result, cur)
		}
		for _, ch := range cur.ChildElements() {
			walk(ch)
		}
	}

	walk(el)
	return result
}

func convertDocFiles(files []file, w http.ResponseWriter, response myResponse) ([]file, bool) {

	for k, f := range files {
		ext := strings.ToLower(filepath.Ext(f.name))
		outputDir := filepath.Join(f.path, "docx")

		if err := os.MkdirAll(outputDir, 0755); err != nil {
			color.Red("Не удалось создать папку %s: %s", outputDir, err)
			response["error"] = "Не удалось создать папку"
			SendResponse(w, response)
			return nil, false
		}

		baseName := strings.TrimSuffix(f.name, filepath.Ext(f.name))

		switch ext {
		case ".doc":
			inputFile := filepath.Join(f.path, f.name)
			outputFile := filepath.Join(outputDir, baseName+".docx")

			color.Cyan("Конвертация: %s", f.name)
			cmd := exec.Command(wordconvPath, "-oice", "-nme", inputFile, outputFile)
			out, err := cmd.CombinedOutput()
			if err != nil {
				color.Red("wordconv ошибка для %s: %s", f.name, err)
				if len(out) > 0 {
					color.Yellow("wordconv output: %s", string(out))
				}
				response["error"] = fmt.Sprintf("Не удалось конвертировать файл: %s", f.name)
				SendResponse(w, response)
				return nil, false
			}

			if err := waitConvertedFile(outputFile, 200, 50*time.Millisecond); err != nil {
				color.Red("Файл не готов после конвертации %s: %s", f.name, err)
				response["error"] = fmt.Sprintf("Файл DOCX не готов: %s", f.name)
				SendResponse(w, response)
				return nil, false
			}

			color.Green("Сконвертирован: %s → %s", f.name, outputFile)
			files[k].ext = "docx"
			files[k].parsePath = outputFile

		case ".xlsx":
			inputFile := filepath.Join(f.path, f.name)
			outputFile := filepath.Join(outputDir, baseName+".xlsx")

			if err := copyFile(inputFile, outputFile); err != nil {
				color.Red("Ошибка копирования %s: %s", f.name, err)
				response["error"] = fmt.Sprintf("Не удалось скопировать файл: %s", f.name)
				SendResponse(w, response)
				return nil, false
			}

			color.Green("Скопирован: %s → %s", f.name, outputFile)
			files[k].ext = "xlsx"
			files[k].parsePath = outputFile
		}
	}

	return files, true
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()

	_, err = io.Copy(out, in)
	return err
}

func waitConvertedFile(fileName string, attempts int, delay time.Duration) error {
	var lastSize int64 = -1

	for i := 0; i < attempts; i++ {
		info, err := os.Stat(fileName)
		if err == nil && info.Size() > 0 && info.Size() == lastSize {
			f, err := os.Open(fileName)
			if err == nil {
				f.Close()
				return nil
			}
		}
		if err == nil {
			lastSize = info.Size()
		}
		time.Sleep(delay)
	}

	return fmt.Errorf("файл не стабилизировался: %s", fileName)
}

func unzipFile(src, destDir string) error {
	r, err := zip.OpenReader(src)
	if err != nil {
		return fmt.Errorf("открытие zip %s: %w", src, err)
	}
	defer r.Close()

	for _, f := range r.File {
		destPath := filepath.Join(destDir, f.Name)

		// Защита от zip-slip
		if !strings.HasPrefix(
			filepath.Clean(destPath)+string(os.PathSeparator),
			filepath.Clean(destDir)+string(os.PathSeparator),
		) {
			return fmt.Errorf("небезопасный путь: %s", f.Name)
		}

		if f.FileInfo().IsDir() {
			os.MkdirAll(destPath, 0755)
			continue
		}

		if err := os.MkdirAll(filepath.Dir(destPath), 0755); err != nil {
			return err
		}

		outFile, err := os.Create(destPath)
		if err != nil {
			return err
		}

		rc, err := f.Open()
		if err != nil {
			outFile.Close()
			return err
		}

		_, err = io.Copy(outFile, rc)
		rc.Close()
		outFile.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func unzipFiles(files []file, w http.ResponseWriter, response myResponse) ([]file, bool) {
	for k, f := range files {
		if f.parsePath == "" {
			continue
		}

		// Папка рядом с файлом, называется так же без расширения
		baseName := strings.TrimSuffix(f.name, filepath.Ext(f.name))
		unzipDir := filepath.Join(filepath.Dir(f.parsePath), fmt.Sprintf("%s_%d", baseName, f.idlayoutsFile))

		color.Cyan("Распаковка: %s → %s", f.parsePath, unzipDir)

		if err := unzipFile(f.parsePath, unzipDir); err != nil {
			color.Red("Ошибка распаковки %s: %s", f.parsePath, err)
			response["error"] = fmt.Sprintf("Не удалось распаковать файл: %s", f.name)
			SendResponse(w, response)
			return nil, false
		}

		files[k].unzipPath = unzipDir // сохраняем путь к распакованной папке
		color.Green("Распакован: %s", baseName)
	}
	return files, true
}

func detectDocTypes(files []file, w http.ResponseWriter, response myResponse) ([]file, bool) {
	for k, f := range files {
		if f.ext != "docx" || f.unzipPath == "" {
			continue
		}

		xmlPath := filepath.Join(f.unzipPath, "word", "document.xml")
		xdoc := etree.NewDocument()
		if err := xdoc.ReadFromFile(xmlPath); err != nil {
			color.Red("Ошибка чтения %s: %s", f.name, err)
			response["error"] = fmt.Sprintf("Не удалось прочитать файл: %s", f.name)
			SendResponse(w, response)
			return nil, false
		}

		root := xdoc.Root()
		if root == nil {
			color.Yellow("Пустой XML: %s", f.name)
			continue
		}

		var docType string
		paragraphs := findElementsByLocalName(root, "p")
		color.Yellow("DEBUG %s: paragraphs=%d", f.name, len(paragraphs))
		for i, p := range paragraphs {
			if i >= 5 {
				break
			}
			txt := getParagraphText(p)
			color.Yellow("DEBUG p[%d] tag=[%s] text=[%s]", i, p.Tag, txt)
		}
		for _, p := range paragraphs {
			text := getParagraphText(p)
			if text == "" {
				continue
			}

			normalized := strings.ReplaceAll(text, " :", ":")
			normalized = strings.ReplaceAll(normalized, " ,", ",")
			normalized = strings.Join(strings.Fields(normalized), " ")

			if strings.Contains(normalized, "Заказ:") {
				docType = fileTypeSummary
				break
			}
			if strings.Contains(normalized, "ПодНестинг:") {
				docType = fileTypeLayout
				break
			}
		}

		if docType == "" {
			color.Yellow("Неизвестный тип: %s", f.name)
			continue
		}

		files[k].docType = docType
		color.Cyan("Тип [%s]: %s", docType, f.name)
	}

	return files, true
}

func insertLayoutWithParts(idOrders string, f file, layout *LayoutDoc, summaryDetails []SummaryDetailRow) error {
	summaryIdx := make(map[string]SummaryDetailRow, len(summaryDetails))
	for _, sd := range summaryDetails {
		key := normalizePartName(sd.FileName)
		summaryIdx[key] = sd
		color.Yellow("DEBUG summary raw=%q norm=%q need=%d placed=%d", sd.FileName, key, sd.QtyNeeded, sd.QtyPlaced)
	}

	var qtePlanAll, qteFactAll int
	for _, p := range layout.Parts {
		key := normalizePartName(p.FileName)

		if sd, ok := summaryIdx[key]; ok {
			qtePlanAll += sd.QtyNeeded
			qteFactAll += sd.QtyPlaced
			color.Green("MATCH raw=%q norm=%q need=%d placed=%d", p.FileName, key, sd.QtyNeeded, sd.QtyPlaced)
		} else {
			color.Red("NO MATCH raw=%q norm=%q", p.FileName, key)
		}
	}

	h := layout.Header
	timeLayout := normalizedLayoutTime(h.FillTime)

	query := `
		INSERT INTO layouts (
			idlayouts,
			orders_id_orders,
			version,
			version_date,
			users_id_users,
			name,
			x,
			y,
			material,
			tickness,
			ux,
			uy,
			qte,
			qte_piece,
			weight_total,
			weight_sheet,
			weight_sceleton,
			effectiv,
			machine,
			laser,
			time_layout,
			qte_plan_all,
			qte_fact_all,
			layouts_file_idlayouts_file,
			img
		) VALUES (
			NULL,
			?,
			(
				SELECT COALESCE(MAX(l.version) + 1, 1)
				FROM layouts l
				WHERE l.orders_id_orders = ?
				  AND l.name LIKE ?
			),
			NOW(),
			1,
			?,
			?,
			?,
			?,
			?,
			?,
			?,
			?,
			?,
			?,
			?,
			?,
			?,
			?,
			?,
			?,
			?,
			?,
			?,
			?
		)
	`

	res, err := db.Exec(
		query,
		idOrders,         // orders_id_orders
		idOrders,         // subquery orders_id_orders
		h.NestingName,    // subquery name like
		h.NestingName,    // name
		h.SizeX,          // x
		h.SizeY,          // y
		h.Material,       // material
		h.Thickness,      // tickness
		h.UsedSizeX,      // ux
		h.UsedSizeY,      // uy
		h.SheetQty,       // qte
		h.PartsQty,       // qte_piece
		h.WeightParts,    // weight_total
		h.WeightSheet,    // weight_sheet
		h.WeightSkeleton, // weight_sceleton
		h.Efficiency,     // effectiv
		h.Machine,        // machine
		h.Laser,          // laser
		timeLayout,       // time_layout
		qtePlanAll,       // qte_plan_all
		qteFactAll,       // qte_fact_all
		f.idlayoutsFile,  // layouts_file_idlayouts_file
		"image1.png",     // img
	)
	if err != nil {
		return fmt.Errorf("insert layout %s: %w", h.NestingName, err)
	}

	layoutID, err := res.LastInsertId()
	if err != nil {
		return fmt.Errorf("lastInsertId: %w", err)
	}

	color.Green("Layout inserted: %s, id=%d", h.NestingName, layoutID)

	if err := copyLayoutImages(f.unzipPath, idOrders, int64(f.idlayoutsFile)); err != nil {
		color.Yellow("copyLayoutImages warn: %v", err)
	}

	for i, p := range layout.Parts {
		sd, ok := summaryIdx[normalizePartName(p.FileName)]
		if !ok {
			color.Red("NO SUMMARY DETAIL FOR PART raw=%q norm=%q", p.FileName, normalizePartName(p.FileName))
			continue
		}

		// Детали в целевой папке именуются последовательно:
		// первая деталь -> image0.png, вторая -> image1.png
		imgName := fmt.Sprintf("image%d.png", i)

		_, err := db.Exec(`
	INSERT INTO parts (
		idpieces,
		layouts_idlayouts,
		name,
		weight,
		perimeter,
		area,
		qte_per_layout,
		qte_if_pack,
		time_per_part,
		part_x,
		part_y,
		cut_length,
		burn_point,
		img
	) VALUES (
		NULL, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?
	)
`,
			layoutID,
			strings.ReplaceAll(p.FileName, "'", ""),
			p.Weight,
			p.Perimeter,
			p.Area,
			p.Qty,
			sd.QtyNeeded,
			p.CuttingTime,
			sd.SizeX,
			sd.SizeY,
			sd.CutLength,
			sd.Piercings,
			imgName,
		)
		if err != nil {
			return fmt.Errorf("insert part %s: %w", p.FileName, err)
		}
	}

	color.Green("Parts inserted: %d, layout id=%d", len(layout.Parts), layoutID)
	return nil
}

func copyLayoutImages(unzipPath string, idOrders string, layoutID int64) error {
	mediaPath := filepath.Join(unzipPath, "word", "media")
	destDir := filepath.Join(imagesWebPath, idOrders, fmt.Sprintf("%d", layoutID))

	if err := os.MkdirAll(destDir, 0755); err != nil {
		return fmt.Errorf("mkdir %s: %w", destDir, err)
	}

	entries, err := os.ReadDir(mediaPath)
	if err != nil {
		return fmt.Errorf("read media dir: %w", err)
	}

	partIdx := 1
	for i, entry := range entries {
		if entry.IsDir() {
			continue
		}

		src := filepath.Join(mediaPath, entry.Name())
		ext := strings.ToLower(filepath.Ext(entry.Name()))

		switch {
		case i == 0 && ext == ".emf":
			dst := filepath.Join(destDir, "image0.emf")
			if err := copyFile(src, dst); err != nil {
				return fmt.Errorf("copy layout img %s: %w", entry.Name(), err)
			}
			color.Green("Раскладка: %s -> image0.emf", entry.Name())

		case i == 1:
			color.Yellow("Пропущен логотип: %s", entry.Name())

		default:
			dstName := fmt.Sprintf("image%d%s", partIdx, ext)
			dst := filepath.Join(destDir, dstName)
			if err := copyFile(src, dst); err != nil {
				return fmt.Errorf("copy part img %s: %w", entry.Name(), err)
			}
			color.Green("Деталь: %s -> %s", entry.Name(), dstName)
			partIdx++
		}
	}

	return nil
}
func processFiles(files []file, idOrders string, w http.ResponseWriter, response myResponse) bool {

	// ── 1. Разделяем на сводный и раскладки ──────────────────
	var summaryFile *file
	var layoutFiles []file

	for i := range files {
		if files[i].ext != "docx" || files[i].unzipPath == "" {
			continue
		}
		switch files[i].docType {
		case fileTypeSummary:
			summaryFile = &files[i]
		case fileTypeLayout:
			layoutFiles = append(layoutFiles, files[i])
		}
	}

	if summaryFile == nil {
		color.Red("Сводный файл не найден")
		response["error"] = "Сводный файл не найден"
		SendResponse(w, response)
		return false
	}

	color.Cyan("Сводный: %s", summaryFile.name)
	color.Cyan("Раскладок: %d", len(layoutFiles))

	// ── 2. Парсим сводный ─────────────────────────────────────
	summaryDoc, err := parseSummaryDoc(summaryFile.unzipPath)
	if err != nil {
		color.Red("Ошибка парсинга сводного %s: %s", summaryFile.name, err)
		response["error"] = "Ошибка парсинга сводного файла"
		SendResponse(w, response)
		return false
	}

	color.Green("Сводный распарсен: %s, деталей=%d", summaryDoc.Header.OrderName, len(summaryDoc.Details))
	dumpSummaryDoc(summaryDoc)

	// ── 3. Парсим и записываем каждую раскладку ───────────────
	for _, lf := range layoutFiles {
		layoutDoc, err := parseLayoutDoc(lf.unzipPath)
		if err != nil {
			color.Red("Ошибка парсинга раскладки %s: %s", lf.name, err)
			response["error"] = fmt.Sprintf("Ошибка парсинга раскладки: %s", lf.name)
			SendResponse(w, response)
			return false
		}

		color.Cyan("Раскладка: %s, деталей=%d", layoutDoc.Header.NestingName, len(layoutDoc.Parts))
		color.Cyan("Раскладка: %s, деталей=%d", layoutDoc.Header.NestingName, len(layoutDoc.Parts))
		dumpLayoutDoc(layoutDoc)
		dumpLayoutMatches(layoutDoc, summaryDoc.Details)
		color.Yellow("LAYOUT HEADER: Nesting=%q Date=%q Material=%q Thickness=%.3f SizeX=%.3f SizeY=%.3f UsedX=%.3f UsedY=%.3f SheetQty=%d FillTime=%q PartsQty=%d WeightParts=%.3f WeightSheet=%.3f Skeleton=%.3f Efficiency=%.3f Machine=%q Laser=%q",
			layoutDoc.Header.NestingName,
			layoutDoc.Header.Date,
			layoutDoc.Header.Material,
			layoutDoc.Header.Thickness,
			layoutDoc.Header.SizeX,
			layoutDoc.Header.SizeY,
			layoutDoc.Header.UsedSizeX,
			layoutDoc.Header.UsedSizeY,
			layoutDoc.Header.SheetQty,
			layoutDoc.Header.FillTime,
			layoutDoc.Header.PartsQty,
			layoutDoc.Header.WeightParts,
			layoutDoc.Header.WeightSheet,
			layoutDoc.Header.WeightSkeleton,
			layoutDoc.Header.Efficiency,
			layoutDoc.Header.Machine,
			layoutDoc.Header.Laser,
		)
		if err := insertLayoutWithParts(idOrders, lf, layoutDoc, summaryDoc.Details); err != nil {
			color.Red("Ошибка записи в БД %s: %s", lf.name, err)
			response["error"] = fmt.Sprintf("Ошибка записи раскладки: %s", lf.name)
			SendResponse(w, response)
			return false
		}
	}

	return true
}

// Извлекает весь текст из параграфа <w:p>
// Текст всего параграфа <w:p>
func getParagraphText(p *etree.Element) string {
	var sb strings.Builder

	var walk func(el *etree.Element)
	walk = func(el *etree.Element) {
		if el == nil {
			return
		}
		if tagIs(el.Tag, "t") {
			sb.WriteString(el.Text())
			return
		}
		for _, ch := range el.ChildElements() {
			walk(ch)
		}
	}

	walk(p)
	return normalizeDocText(sb.String())
}

func getCellText(tc *etree.Element) string {
	var sb strings.Builder

	var walk func(el *etree.Element)
	walk = func(el *etree.Element) {
		if el == nil {
			return
		}
		if tagIs(el.Tag, "t") {
			sb.WriteString(el.Text())
			return
		}
		for _, ch := range el.ChildElements() {
			walk(ch)
		}
	}

	walk(tc)
	return normalizeDocText(sb.String())
}

func getRowCells(tr *etree.Element) []string {
	var cells []string
	for _, tc := range findElementsByLocalName(tr, "tc") {
		cells = append(cells, getCellText(tc))
	}
	return cells
}

// Извлекает текст из ячейки таблицы <w:tc>

// "Ключ : Значение" → (ключ, значение, ok)
func parseKV(line string) (string, string, bool) {
	idx := strings.Index(line, ":")
	if idx < 0 {
		return "", "", false
	}
	return strings.TrimSpace(line[:idx]), strings.TrimSpace(line[idx+1:]), true
}

func splitHeaderPairs(s string) []string {
	keys := []string{
		"ПодНестинг:",
		"Дата:",
		"Материал:",
		"Размер:",
		"Используемый размер:",
		"Кол-во листов:",
		"Время заполнения листа:",
		"Кол-во деталей:",
		"Общ.вес деталей:",
		"Вес листа:",
		"Вес «скелета»:",
		"Эффективность:",
		"Конструктор:",
		"Станок:",
		"Лазер:",
	}

	var parts []string
	rest := s

	for len(rest) > 0 {
		bestPos := -1
		bestKey := ""

		for _, k := range keys {
			pos := strings.Index(rest, k)
			if pos >= 0 && (bestPos == -1 || pos < bestPos) {
				bestPos = pos
				bestKey = k
			}
		}

		if bestPos == -1 {
			break
		}

		if bestPos > 0 {
			rest = rest[bestPos:]
		}

		nextPos := -1
		for _, k := range keys {
			if k == bestKey {
				continue
			}
			pos := strings.Index(rest[len(bestKey):], k)
			if pos >= 0 {
				pos += len(bestKey)
				if nextPos == -1 || pos < nextPos {
					nextPos = pos
				}
			}
		}

		if nextPos == -1 {
			parts = append(parts, strings.TrimSpace(rest))
			break
		}

		parts = append(parts, strings.TrimSpace(rest[:nextPos]))
		rest = rest[nextPos:]
	}

	return parts
}

func toFloat(s string) float64 {
	s = strings.TrimSpace(strings.Split(s, " ")[0]) // убираем единицы "40.138 (KG)"
	v, _ := strconv.ParseFloat(s, 64)
	return v
}

func toInt(s string) int {
	v, _ := strconv.Atoi(strings.TrimSpace(s))
	return v
}

func normalizeDocText(s string) string {
	s = strings.ReplaceAll(s, "\u00a0", " ")
	s = strings.ReplaceAll(s, "\t", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")

	for strings.Contains(s, "  ") {
		s = strings.ReplaceAll(s, "  ", " ")
	}

	s = strings.ReplaceAll(s, " :", ":")
	s = strings.ReplaceAll(s, ": ", ": ")
	s = strings.ReplaceAll(s, " ,", ",")
	s = strings.ReplaceAll(s, "( ", "(")
	s = strings.ReplaceAll(s, " )", ")")

	return strings.TrimSpace(s)
}
func normalizedLayoutTime(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "00:00:00"
	}
	return s
}
func normalizePartName(s string) string {
	s = strings.TrimSpace(s)
	s = strings.ToLower(s)
	s = strings.ReplaceAll(s, "\\", "/")
	s = filepath.Base(s)

	ext := strings.ToLower(filepath.Ext(s))
	if ext != "" {
		s = strings.TrimSuffix(s, ext)
	}

	s = strings.ReplaceAll(s, "х", "x")
	s = strings.ReplaceAll(s, "Х", "x")
	s = strings.ReplaceAll(s, "×", "x")

	s = strings.ReplaceAll(s, ".dft", "")
	s = strings.ReplaceAll(s, ".dxf", "")
	s = strings.ReplaceAll(s, ".dwg", "")

	s = strings.ReplaceAll(s, "  ", " ")
	for strings.Contains(s, "  ") {
		s = strings.ReplaceAll(s, "  ", " ")
	}

	return strings.TrimSpace(s)
}

func parseSummaryDoc(unzipPath string) (*SummaryDoc, error) {
	xmlPath := filepath.Join(unzipPath, "word", "document.xml")

	xdoc := etree.NewDocument()
	if err := xdoc.ReadFromFile(xmlPath); err != nil {
		return nil, fmt.Errorf("document.xml: %w", err)
	}

	root := xdoc.Root()
	if root == nil {
		return nil, fmt.Errorf("w:body: root is nil")
	}

	doc := &SummaryDoc{}

	body := root.FindElement(".//w:body")
	if body == nil {
		return nil, fmt.Errorf("w:body not found")
	}

	for _, child := range body.ChildElements() {
		switch {
		case tagIs(child.Tag, "p"):
			// Шапка "Заказ:", "Дата:", "Станок:" и т.п.
			text := getParagraphText(child)
			if text == "" {
				continue
			}
			text = normalizeDocText(text)

			key, val, ok := parseKV(text)
			if !ok {
				continue
			}

			switch key {
			case "Заказ":
				doc.Header.OrderName = val
			case "Дата":
				doc.Header.Date = val
			case "Станок":
				doc.Header.Machine = val
			case "Общ.к-во листов":
				doc.Header.TotalSheets = toInt(val)
			case "Общ.к-во подНестингов":
				doc.Header.TotalNesting = toInt(val)
			case "К-во размещенных деталей":
				doc.Header.PartsPlaced = toInt(val)
			case "К-во заказаных деталей":
				doc.Header.PartsOrdered = toInt(val)
			case "Общ.время":
				doc.Header.TotalTime = val
			case "Эффективность":
				doc.Header.Efficiency = val
			}

		case tagIs(child.Tag, "tbl"):
			rows := findElementsByLocalName(child, "tr")
			color.Yellow("DEBUG summary: tbl rows=%d", len(rows))
			if len(rows) <= 1 {
				continue
			}

			header := getRowCells(rows[0])
			headerNorm := make([]string, len(header))
			for i, h := range header {
				headerNorm[i] = normalizeDocText(h)
			}
			color.Yellow("DEBUG summary: header=%v", headerNorm)

			// Определяем тип таблицы по заголовку
			isNestings := len(headerNorm) >= 3 &&
				strings.Contains(headerNorm[1], "Предварительный просмотр") &&
				strings.Contains(headerNorm[2], "Размер по X")

			isDetails := len(headerNorm) >= 5 &&
				strings.Contains(headerNorm[1], "Список деталей") &&
				strings.Contains(headerNorm[len(headerNorm)-2], "Размер X") &&
				strings.Contains(headerNorm[len(headerNorm)-1], "Размер Y")

			isMaterials := len(headerNorm) >= 4 &&
				strings.Contains(headerNorm[0], "Материал") &&
				strings.Contains(headerNorm[1], "Толщина") &&
				strings.Contains(headerNorm[2], "Размер по X")

			switch {
			case isNestings:
				// Таблица поднестингов
				for _, tr := range rows[1:] {
					cells := getRowCells(tr)
					if len(cells) < 9 {
						continue
					}
					n := SummaryNestingRow{
						Number:     toInt(cells[0]),
						SizeX:      toFloat(cells[1]),
						SizeY:      toFloat(cells[2]),
						Material:   cells[3],
						Thickness:  toFloat(cells[4]),
						Efficiency: toFloat(cells[5]),
						TimeOne:    cells[6],
						TimeTotal:  cells[7],
						Qty:        toInt(cells[8]),
					}
					doc.Nestings = append(doc.Nestings, n)
				}

			case isDetails:
				// Таблица деталей
				for _, tr := range rows[1:] {
					cells := getRowCells(tr)
					if len(cells) < 12 {
						continue
					}
					d := SummaryDetailRow{
						Number:    toInt(cells[0]),
						FileName:  cells[1],
						Material:  cells[2],
						Thickness: toFloat(cells[3]),
						QtyNeeded: toInt(cells[4]),
						QtyPlaced: toInt(cells[5]),
						CutLength: toFloat(cells[6]),
						Piercings: toInt(cells[7]),
						Area:      toFloat(cells[8]),
						// cells[9] — Preview
						SizeX: toFloat(cells[10]), // Размер X
						SizeY: toFloat(cells[11]), // Размер Y
					}
					doc.Details = append(doc.Details, d)
				}

			case isMaterials:
				// Таблица материалов
				for _, tr := range rows[1:] {
					cells := getRowCells(tr)
					if len(cells) < 5 {
						continue
					}
					m := SummaryMaterialRow{
						Material:  cells[0],
						Thickness: toFloat(cells[1]),
						SizeX:     toFloat(cells[2]),
						SizeY:     toFloat(cells[3]),
						SheetQty:  toInt(cells[4]),
					}
					doc.Materials = append(doc.Materials, m)
				}

			default:
				// служебные/левые таблицы — игнорируем
			}
		}
	}

	return doc, nil
}

func parseLayoutDoc(unzipPath string) (*LayoutDoc, error) {
	xmlPath := filepath.Join(unzipPath, "word", "document.xml")

	xdoc := etree.NewDocument()
	if err := xdoc.ReadFromFile(xmlPath); err != nil {
		return nil, fmt.Errorf("чтение document.xml: %w", err)
	}

	root := xdoc.Root()
	if root == nil {
		return nil, fmt.Errorf("root is nil")
	}

	body := root.FindElement(".//w:body")
	if body == nil {
		return nil, fmt.Errorf("w:body не найден")
	}

	color.Yellow("DEBUG layout body children=%d", len(body.ChildElements()))
	for i, child := range body.ChildElements() {
		if i >= 10 {
			break
		}
		color.Yellow("DEBUG child[%d] tag=%q text=%q", i, child.Tag, getParagraphText(child))
	}

	doc := &LayoutDoc{}

	for _, child := range body.ChildElements() {
		switch {
		case tagIs(child.Tag, "p"):
			text := getParagraphText(child)
			if text == "" {
				continue
			}
			text = normalizeDocText(text)

			key, val, ok := parseKV(text)
			if !ok {
				continue
			}

			switch key {
			case "Дата":
				doc.Header.Date = val
			case "Станок":
				doc.Header.Machine = val
			case "Лазер":
				doc.Header.Laser = val
			case "Кол-во листов":
				doc.Header.SheetQty = toInt(val)
			case "Время заполнения листа":
				doc.Header.FillTime = val
			case "Кол-во деталей":
				doc.Header.PartsQty = toInt(val)
			case "Общ.вес деталей":
				doc.Header.WeightParts = toFloat(val)
			case "Вес листа":
				doc.Header.WeightSheet = toFloat(val)
			case "Вес «скелета»":
				doc.Header.WeightSkeleton = toFloat(val)
			case "Эффективность":
				doc.Header.Efficiency = toFloat(strings.TrimSpace(strings.TrimSuffix(val, "%")))
			case "Материал":
				matParts := strings.Split(val, "(")
				doc.Header.Material = strings.TrimSpace(matParts[0])
				if len(matParts) > 1 {
					th := strings.TrimSpace(matParts[1])
					th = strings.TrimSuffix(th, ")")
					th = strings.ReplaceAll(th, "мм", "")
					doc.Header.Thickness = toFloat(strings.TrimSpace(th))
				}
			case "Размер":
				mainPart := strings.Split(val, "(")[0]
				xy := strings.Split(mainPart, "x")
				if len(xy) == 2 {
					doc.Header.SizeX = toFloat(strings.TrimSpace(xy[0]))
					doc.Header.SizeY = toFloat(strings.TrimSpace(xy[1]))
				}
			case "Используемый размер":
				xy := strings.Split(val, "x")
				if len(xy) == 2 {
					doc.Header.UsedSizeX = toFloat(strings.TrimSpace(xy[0]))
					doc.Header.UsedSizeY = toFloat(strings.TrimSpace(xy[1]))
				}
			}

		case tagIs(child.Tag, "tbl"):
			tableText := normalizeDocText(getParagraphText(child))
			color.Yellow("DEBUG tbl text=%q", tableText)

			if strings.Contains(tableText, "ПодНестинг:") {
				keyvals := splitHeaderPairs(tableText)
				for _, line := range keyvals {
					key, val, ok := parseKV(line)
					if !ok {
						continue
					}

					switch key {
					case "ПодНестинг":
						parts := strings.Split(val, ",")
						doc.Header.NestingName = strings.TrimSpace(parts[0])

						if len(parts) > 1 {
							inner := strings.TrimSpace(parts[1])
							inner = strings.Trim(inner, "()")
							fields := strings.Fields(inner)
							if len(fields) >= 3 {
								doc.Header.NestingNum = toInt(strings.TrimPrefix(fields[0], "#"))
								doc.Header.NestingTotal = toInt(fields[2])
							}
						}

					case "Дата":
						doc.Header.Date = val
					}
				}
				continue
			}

			if strings.Contains(tableText, "Материал:") || strings.Contains(tableText, "Размер:") {
				keyvals := splitHeaderPairs(tableText)
				for _, line := range keyvals {
					key, val, ok := parseKV(line)
					if !ok {
						continue
					}

					switch key {
					case "Материал":
						matParts := strings.Split(val, "(")
						doc.Header.Material = strings.TrimSpace(matParts[0])
						if len(matParts) > 1 {
							th := strings.TrimSpace(matParts[1])
							th = strings.TrimSuffix(th, ")")
							th = strings.ReplaceAll(th, "мм", "")
							doc.Header.Thickness = toFloat(strings.TrimSpace(th))
						}

					case "Размер":
						mainPart := strings.Split(val, "(")[0]
						xy := strings.Split(mainPart, "x")
						if len(xy) == 2 {
							doc.Header.SizeX = toFloat(strings.TrimSpace(xy[0]))
							doc.Header.SizeY = toFloat(strings.TrimSpace(xy[1]))
						}

					case "Используемый размер":
						xy := strings.Split(val, "x")
						if len(xy) == 2 {
							doc.Header.UsedSizeX = toFloat(strings.TrimSpace(xy[0]))
							doc.Header.UsedSizeY = toFloat(strings.TrimSpace(xy[1]))
						}

					case "Кол-во листов":
						doc.Header.SheetQty = toInt(val)

					case "Время заполнения листа":
						doc.Header.FillTime = val

					case "Кол-во деталей":
						doc.Header.PartsQty = toInt(val)

					case "Общ.вес деталей":
						doc.Header.WeightParts = toFloat(val)

					case "Вес листа":
						doc.Header.WeightSheet = toFloat(val)

					case "Вес «скелета»":
						doc.Header.WeightSkeleton = toFloat(val)

					case "Эффективность":
						doc.Header.Efficiency = toFloat(strings.TrimSpace(strings.TrimSuffix(val, "%")))

					case "Станок":
						doc.Header.Machine = val

					case "Лазер":
						doc.Header.Laser = val
					}
				}
				continue
			}

			rows := findElementsByLocalName(child, "tr")
			if len(rows) <= 1 {
				continue
			}

			header := getRowCells(rows[0])
			headerNorm := make([]string, len(header))
			for i, h := range header {
				headerNorm[i] = normalizeDocText(h)
			}

			isPartsTable := len(headerNorm) >= 8 &&
				strings.Contains(headerNorm[0], "Num") &&
				strings.Contains(headerNorm[1], "Part file name") &&
				strings.Contains(headerNorm[2], "Preview") &&
				strings.Contains(headerNorm[3], "Weight") &&
				strings.Contains(headerNorm[4], "Perimeter") &&
				strings.Contains(headerNorm[5], "Area") &&
				strings.Contains(headerNorm[6], "Qty")

			if !isPartsTable {
				continue
			}

			for _, tr := range rows[1:] {
				cells := getRowCells(tr)
				if len(cells) < 8 || toInt(cells[0]) == 0 {
					continue
				}

				doc.Parts = append(doc.Parts, LayoutPartRow{
					Number:      toInt(cells[0]),
					FileName:    cells[1],
					Weight:      toFloat(cells[3]),
					Perimeter:   toFloat(cells[4]),
					Area:        toFloat(cells[5]),
					Qty:         toInt(cells[6]),
					CuttingTime: cells[7],
				})
			}
		}
	}

	return doc, nil
}

func handleRequest(w http.ResponseWriter, r *http.Request) {
	response := make(map[string]string)

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
	w.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS")

	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusOK)
		return
	}

	if r.Method != http.MethodPost {
		response["error"] = "Разрешен только POST"
		SendResponse(w, response)
		return
	}

	contentType := r.Header.Get("Content-Type")
	if contentType != "application/json" && !strings.HasPrefix(contentType, "application/json;") {
		response["error"] = "Content-Type must be application/json"
		SendResponse(w, response)
		return
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		color.Red("Ошибка чтения тела запроса: %s", err)
		response["error"] = "Ошибка чтения тела запроса"
		SendResponse(w, response)
		return
	}
	defer r.Body.Close()

	var dat map[string]interface{}
	if err := json.Unmarshal(body, &dat); err != nil {
		color.Red("Ошибка парсинга JSON: %s", err)
		response["error"] = "Невалидный JSON"
		SendResponse(w, response)
		return
	}

	idOrders := fmt.Sprint(dat["id_orders"])
	idUser := fmt.Sprint(dat["user"])

	if idOrders == "" || idOrders == "<nil>" {
		response["error"] = "Не передан id_orders"
		SendResponse(w, response)
		return
	}

	color.Green("Заказ получен: %s от пользователя # %s", idOrders, idUser)

	var filesQte int
	err = db.QueryRow(
		"SELECT COUNT(idlayouts_file) FROM layouts_file WHERE parsed = 0 AND orders_id_orders = ?",
		idOrders,
	).Scan(&filesQte)
	if err != nil {
		color.Red("Не удалось получить количество файлов: %s", err)
		response["error"] = "Не удалось получить количество файлов"
		SendResponse(w, response)
		return
	}

	color.Cyan("Кол-во файлов для обработки: %d", filesQte)

	if filesQte == 0 {
		color.Yellow("Все файлы обработаны")
		response["error"] = "Все файлы обработаны"
		SendResponse(w, response)
		return
	}

	rows, err := db.Query(
		"SELECT idlayouts_file, name, path, parsed, main_file, type AS filetype FROM layouts_file WHERE parsed = 0 AND orders_id_orders = ?",
		idOrders,
	)
	if err != nil {
		color.Red("Ошибка получения списка файлов: %s", err)
		response["error"] = "Не удалось получить список файлов"
		SendResponse(w, response)
		return
	}
	defer rows.Close()
	var files []file
	for rows.Next() {

		var fl file
		err := rows.Scan(&fl.idlayoutsFile, &fl.name, &fl.path, &fl.parsed, &fl.mainFile, &fl.fileType) // check err
		if err != nil {
			color.Red("Ошибка чтения строки результата: %s", err)
			response["error"] = "Ошибка чтения данных файла"
			SendResponse(w, response)
			return
		}

		color.White("Файл #%d | %s | %s | type=%s | main=%s | parsed=%s",
			fl.idlayoutsFile, fl.name, fl.path, fl.parsed, fl.mainFile, fl.fileType)

		files = append(files, fl)
	}

	if err = rows.Err(); err != nil {
		color.Red("Ошибка во время перебора строк: %s", err)
		response["error"] = "Ошибка обработки результатов запроса"
		SendResponse(w, response)
		return
	}

	response["status"] = "success"
	response["message"] = "Обработка завершена успешно"
	SendResponse(w, response)

	files, ok := convertDocFiles(files, w, response)
	if !ok {
		return
	}

	color.Green("Конвертация завершена")
	files, ok = unzipFiles(files, w, response)
	if !ok {
		return
	}
	color.Green("Распаковка завершена")

	files, ok = detectDocTypes(files, w, response)
	if !ok {
		return
	}

	color.Green("Типы файлов определены")

	if !processFiles(files, idOrders, w, response) {
		return
	}

	_, err = db.Exec(
		"UPDATE layouts_file SET parsed = 1 WHERE parsed = 0 AND orders_id_orders = ?",
		idOrders,
	)
	if err != nil {
		color.Red("UPDATE layoutsfile parsed=1 error: %v", err)
		response["error"] = "Файлы обработаны, но не удалось обновить статус parsed"
	} else {
		response["success"] = "Данные обработаны"
	}

	SendResponse(w, response)

	color.Green("Все раскладки обработаны")
}

func main() {
	var err error
	dsn := fmt.Sprintf("%s:%s@tcp(%s:%s)/%s?parseTime=true", dbUser, dbPass, dbHost, dbPort, dbName)
	db, err = sql.Open("mysql", dsn)
	if err != nil {
		color.Red("Ошибка строки подключения: %s", err)
		return
	}
	defer db.Close()

	if err = db.Ping(); err != nil {
		color.Red("База данных недоступна: %s", err)
		return
	}

	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(5 * time.Minute)

	color.Green("База данных подключена успешно")

	http.HandleFunc("/parse", handleRequest)
	color.Green("Сервер разборки раскладок успешно загружен на ", serverAddr)
	if err := http.ListenAndServe(serverAddr, nil); err != nil {
		color.Red("Ошибка запуска сервера: %s", err)
	}
}
