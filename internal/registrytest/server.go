package registrytest

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
)

const listings = "/content/dam/miteco/es/cambio-climatico/temas/registro-huella/listados/"

// Upstream paths served by Server.
const (
	FootprintsPath = listings + "listadohuelladecarbono.xlsx"
	ProjectsPath   = listings + "listadoproyectosdeabsorcion.xlsx"
	MovementsPath  = listings + "listadomovimientos.xlsx"
)

// LastModified is the validator that Server sends, copied from the live file.
const LastModified = "Fri, 04 Dec 2026 09:26:22 GMT"

// Contact is personal data in the contact column that must never reach any output.
const Contact = "PROMOTOR EJEMPLO, S.L.\n600000000\nPersona Ficticia\npersona@example.org"

// broken stands for the sheets that must never be parsed.
const broken = `<!DOCTYPE x [<!ENTITY a "b">]><worksheet>&a;<unclosed`

// FootprintHeader is the live header row, with its line breaks and trailing spaces.
var FootprintHeader = []any{"CÓDIGO", "NOMBRE ORGANIZACIÓN", "NIF", "SECTOR", "AÑO", "CCAA", "TAMAÑO", "SELLO ", "ALCANCE", "VERIFICA",
	"HUELLA TOTAL \n(tCO2 - tCO2e)", "HUELLA ALCANCE 1+2\n(tCO2 - tCO2e)", "HUELLA ALCANCE 3\n(tCO2 - tCO2e)",
	"HUELLA RELATIVA TOTAL \n(tCO2/ud - tCO2e/ud)", "HUELLA RELATIVA 1+2 \n(tCO2/ud - tCOe2/ud)", "ÍNDICE ACTIVIDAD (ud)", "REDUCCIÓN",
	"% \nCOMPENSACIÓN", "FECHA INSCRIPCIÓN", "NOMBRE VERIFICADORA", "TEXTO COMPENSACIÓN", "TEXTO LÍMITES", "Alcance 1", "Alcance 2"}

const gap = "\u2002\u2002\u2002\u2002\u2002" // an "empty" cell of the live file

// FootprintSheet builds the export sheet with the live header.
func FootprintSheet(rows ...[]any) Sheet {
	return Sheet{Name: "VOLCADO_LISTA", Rows: append([][]any{FootprintHeader}, rows...)}
}

// FootprintRows imitates live rows and their quirks.
func FootprintRows() [][]any {
	return [][]any{
		{"2014-a005", "MELIÁ HOTELES EJEMPLO, S.A.", "A11111111", "I. Hostelería", 2013, "Balears, Illes", "Gran empresa", "CALCULO", "Alcance 1+2 y 3", "Sí", 252216, 214122, 38093, Number("0.23930000000000001"), 0.2, "estancias", "", "", 41850, "Verificadora Ejemplo", "", "Hoteles.", 100000, 114122},
		{"2015-a010", "MELIÁ HOTELES EJEMPLO, S.A.U.", "\tA-11111111", "I. Hostelería", 2014, "Balears, Illes", "Gran empresa", "CALCULO Y REDUZCO", "Alcance 1+2", "No", 200000, 200000, "-", 0.2, 0.2, "estancias", "5,4 % de la media", "", 42360, gap, "", 0, 90000, 110000},
		{"2023-a100", "BODEGA RIOJANA, S.L.", "B22222222", "C. Industria manufacturera", 2023, "Rioja, La", "Pequeña", "CALCULO Y COMPENSO", "Alcance 1+2", "No", Number("71.680000000000007"), Number("71.680000000000007"), "-", 1, 1, 1000, "", 0.52, 45300, "", "Compensa el 52 % de su huella de carbono.", "Bodega.", Number("45.51"), Number("26.17")},
		{"2024-a200", "SIN TOTAL, S.L.", "-", "C. Industria manufacturera", 2024, "Madrid, Comunidad de", "Mediana", "CALCULO", "Alcance 1+2", "No", "", "", "", "", "", "", "", "", 45600, "", "", "Oficinas.", "", ""},
		{"2024-a201", "TRANSPORTES AÑEJOS, S.L.", "B33333333", "H. Transporte y almacenamiento", 2024, "Madrid, Comunidad de", "Mediana", "CALCULO, REDUZCO Y COMPENSO", "Alcance 1+2", "Sí", 500, 500, "-", "", "", "", "", "", 45601, "-", "", "Flota.", 500, 0},
		{"2024-a202", "OFICINA CERO, S.L.", "B44444444", "M. Actividades profesionales, científicas y técnicas", 2024, "Castilla - La Mancha", "Micro", "CALCULO", "Alcance 1+2", "No", 0, 0, "-", 0, 0, "m2", "", "", 45602, "", "", "Oficina.", 0, 0},
		{"2025-a300", "MELIÁ HOTELES EJEMPLO, S.A.", "A11111111", Inline("I. Hostelería"), 2025, Inline("Balears, Illes"), "Gran empresa", "CALCULO", "Alcance 1+2", "Sí", 150000, 150000, "-", nil, nil, nil, nil, nil, 46358, nil, nil, nil, 70000, 80000},
	}
}

var projectTotals = []any{nil, nil, "Nº PROYECTOS INSCRITOS", "Nº PROMOTORES", "SUPERIFICIE TOTAL (ha)", "TOTAL ABS. PREVISTAS\n (t CO2)"}

// Projects is a small project workbook. The three sheets have different columns, as the
// live ones do.
func Projects() []byte {
	report := "https://www.miteco.gob.es/content/dam/miteco/es/cambio-climatico/temas/registro-huella/informes/2015-b005.pdf"
	return Workbook(
		Sheet{Name: "DEFINICIONES", Raw: broken},
		Sheet{Name: "PROYECTOS INSCRITOS", Rows: [][]any{
			{},
			{nil, nil, "FECHA ACTUALIZACIÓN", 46374},
			{},
			projectTotals,
			{nil, nil, 2, 2, 29302.9, "12.045.591"},
			{nil, nil, "(*) Cantidad total de toneladas"},
			{},
			{nil, "Código", "Nombre del proyecto", "Municipio", "Provincia", "CCAA", "Superficie (ha)", "Abs. prevista periodo  perm. (tCO2)", "Abs. bolsa garantía (tCO2)", "Abs. disp. inicio (tCO2)", "Cód. t disponibles al inicio", "Abs. retiradas (tCO2)", "Abs. disponibles (tCO2)", "Cesión a terceros", "Periodo perm. (años)", "Promotor del proyecto", "Datos de contacto", "Fecha de inscripción", "Descripción", "Más información"},
			{nil, "2015-b005", "BOSQUE EJEMPLO", "Bergasa", "Rioja, La", "Rioja, La", 2.5, 191, 3, 35, "2015-b005/00001-00035", 34, 1, "NO", 30, "CALZADOS EJEMPLO, S.A.", Contact, 42348, "Reforestación con Quercus ilex.", report},
			{nil, "2024-b110", "MONTE GALLEGO", "Artes", "Coruña, A", "Galicia", 10, 1000, 20, 200, "2024-b110/00001-00200", 200, 0, "", 40, "COMUNIDAD DE MONTES", Contact, 45300, "Plantación.", "javascript:alert(1)"},
			{nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, ""},
		}},
		Sheet{Name: "PROYECTOS EN REVISIÓN", Rows: [][]any{
			{nil, nil, "FECHA ACTUALIZACIÓN", 46374},
			{nil, "Código", "Nombre del proyecto", "Municipio", "Provincia", "CCAA", "Superficie (ha)", "Abs. prevista periodo  perm. (tCO2)", "Abs. bolsa garantía (tCO2)", "Abs. disp. inicio (tCO2)", "Abs. retiradas (tCO2)", "Abs. disponibles (tCO2)", "Cesión a terceros", "Periodo perm. (años)", "Promotor del proyecto", "Datos de contacto", "Fecha de inscripción", "Descripción", "Motivo de revisión", "Más información"},
			{nil, "2015-b001", "MONTE EN REVISIÓN", "Pego", "Alicante/Alacant", "Comunitat Valenciana", 35, 12595, 230, 2291, 1211, 1080, "SÍ", 40, "BOSQUES EJEMPLO SL", Contact, 42185, "Repoblación.", "Pendiente de documentación", "-"},
		}},
		Sheet{Name: "BAJAS", Rows: [][]any{
			{nil, nil, "FECHA ACTUALIZACIÓN", 46374},
			{nil, "Código", "Nombre del proyecto", "Municipio", "Provincia", "CCAA", "Superficie (ha)", "Periodo perm. (años)", "Promotor del proyecto", "Fecha de inscripción", "Fecha de baja", "Descripción", "Motivo de baja"},
			{nil, "2014-b001", "PROYECTO DE BAJA", "Lerma", "Burgos", "Castilla y León", 4.29, 40, "PROMOTOR SL", 41905, 45936, "Fase I.", "Ausencia del informe de seguimiento"},
		}},
	)
}

// Movements is a small movement workbook.
func Movements() []byte {
	return Workbook(
		Sheet{Name: "COMPENSACIONES", Rows: [][]any{
			{},
			{nil, "LISTADO DE COMPENSACIONES INSCRITAS"},
			{nil, "FECHA DE ACTUALIZACIÓN", 46331},
			{nil, "TOTAL ABSORCIONES COMPENSADAS (tCO2)", 82},
			{nil, "Nº COMPENSACIONES", 2},
			{nil, "* En algunos casos habrá que sumar varios porcentajes. \n"},
			{nil, "ORGANIZACIÓN QUE COMPENSA SU HUELLA DE CARBONO", "NIF", "AÑO HUELLA", "CÓDIGO UNIDADES", "t CO2", "% HUELLA COMPENSADA*", "CÓDIGO  PROYECTO", "NOMBRE PROYECTO (ORIGEN DE LAS UNIDADES UTILIZADAS EN LA COMPENSACIÓN )", "FECHA COMPENSACIÓN"},
			{nil, "ENERGÍA EJEMPLO, S.L.U.", "B55555555", 2024, "2024-b110-d0002300-c0001760/00076-00150", 75, Number("2.9899999999999999E-2"), "2024-b110", "MONTE GALLEGO", 46331},
			{nil, "CALZADOS EJEMPLO, S.A.", "A66666666", 2014, "2015-b005-d0000001-c0000001/00001-00007", 7, 0.1077, "2015-b005", "BOSQUE EJEMPLO", 42356},
		}},
		Sheet{Name: "CANCELACIONES", Rows: [][]any{
			{nil, "FECHA DE ACTUALIZACIÓN", 46331},
			{nil, "PERSONA FÍSICA O JURÍDICA QUE CANCELA", "tCO2", "CÓDIGO UNIDADES", "CÓDIGO  PROYECTO", "NOMBRE PROYECTO (ORIGEN)", "FECHA CANCELACIÓN"},
			{nil, "AEROLÍNEA EJEMPLO", 44, "2024-b110-d0002301-x0000143/00001-00044", "2024-b110", "MONTE GALLEGO", 46297},
		}},
		Sheet{Name: "TRASPASOS", Rows: [][]any{
			{nil, "FECHA DE ACTUALIZACIÓN", 46331},
			{nil, "CEDENTE", "RECEPTOR", nil, "tCO2", "CÓDIGO UNIDADES", "CÓDIGO  PROYECTO", "NOMBRE PROYECTO (ORIGEN)", "FECHA  TRASPASO"},
			{nil, "", "INDUSTRIAS EJEMPLO SAU", nil, 256, "2024-b110-d0002337/00272-00527", "2024-b110", "MONTE GALLEGO", 46331},
		}},
		Sheet{Name: "ANULACIONES Y BOLSA DE GARANTÍA", Rows: [][]any{
			{nil, "FECHA DE ACTUALIZACIÓN", nil, 46331},
			{nil, nil, nil, "t CO2", "%"},
			{nil, "TOTAL BOLSA DE GARANTÍA EMPLEADA", nil, 1403, 0.0065},
			{nil, "CÓDIGO UNIDAD ANULADA", "tCO2", "MOVIMIENTO AFECTADO", "RESPALDO BOLSA GARANTÍA", "FECHA", "PERSONA FÍSICA O JURÍDICA AFECTADA"},
			{},
			{nil, "2015-b005-d0001501-a0000081/00531-00681", 151, "TRASPASO", "No", 46297, "COMERCIO EJEMPLO, S.L."},
		}},
	)
}

// Footprints is a small footprint workbook. Its LISTADO and DATOS sheets are broken on
// purpose, because they must never be parsed.
func Footprints(rows ...[]any) []byte {
	return Workbook(Sheet{Name: "LISTADO", Raw: broken}, Sheet{Name: "DATOS", Raw: broken}, FootprintSheet(rows...), Sheet{Name: "INTRO", Raw: broken})
}

// Server is a fake MITECO server. It supports conditional requests.
type Server struct {
	*httptest.Server
	Hits atomic.Int32
	// Before runs first; it returns true when it has answered the request.
	Before func(w http.ResponseWriter, r *http.Request) bool

	mu     sync.Mutex
	bodies map[string][]byte
}

// New starts a fake server with the three workbooks.
func New(t testing.TB) *Server {
	t.Helper()
	s := &Server{bodies: map[string][]byte{
		FootprintsPath: Footprints(FootprintRows()...),
		ProjectsPath:   Projects(),
		MovementsPath:  Movements(),
	}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

// SetBody replaces one workbook.
func (s *Server) SetBody(path string, body []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bodies[path] = body
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.Hits.Add(1)
	if s.Before != nil && s.Before(w, r) {
		return
	}
	s.mu.Lock()
	body, ok := s.bodies[r.URL.Path]
	s.mu.Unlock()
	if !ok || r.URL.RawQuery != "" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Last-Modified", LastModified)
	if r.Header.Get("If-Modified-Since") == LastModified {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	_, _ = w.Write(body)
}
