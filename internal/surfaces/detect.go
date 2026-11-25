package surfaces

import (
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/Arturblum/agent-diplomat/internal/message"
)

// decl is a declaration found on a diff line.
type decl struct {
	Key      string
	Sig      string
	Exported bool
}

type sigSet map[string]bool

var (
	csMethod  = regexp.MustCompile(`^\s*(?:(public|protected|internal|private)\s+)?(?:(?:static|abstract|virtual|override|async|sealed|final|new|extern|partial|default|synchronized)\s+)*([A-Za-z_][\w<>\[\],.?]*)\s+([A-Za-z_]\w*)\s*\(([^)]*)\)?`)
	csType    = regexp.MustCompile(`^\s*(?:(public|protected|internal|private)\s+)?(?:(?:static|abstract|sealed|partial|readonly|unsafe)\s+)*(class|interface|struct|enum|record)\s+([A-Za-z_]\w*)`)
	notRet    = map[string]bool{"return": true, "new": true, "else": true, "if": true, "for": true, "while": true, "switch": true, "using": true, "throw": true, "await": true, "var": true, "lock": true, "foreach": true, "catch": true, "typeof": true, "nameof": true, "case": true, "yield": true, "do": true, "in": true, "is": true, "as": true}
	goFunc    = regexp.MustCompile(`^func\s+(?:\(\s*\w*\s*\*?\s*(\w+)[^)]*\)\s*)?(\w+)\s*(?:\[[^\]]*\])?\s*\(([^)]*)\)?(.*)$`)
	goType    = regexp.MustCompile(`^type\s+(\w+)\s+(?:struct|interface|\w)`)
	tsExport  = regexp.MustCompile(`^\s*export\s+(?:default\s+)?(?:async\s+)?(function\*?|class|interface|type|enum|const|let|var)\s+(\w+)(.*)$`)
	pyDef     = regexp.MustCompile(`^(\s*)(?:async\s+)?def\s+(\w+)\s*\(([^)]*)\)?`)
	pyClass   = regexp.MustCompile(`^class\s+(\w+)`)
	ifaceName = regexp.MustCompile(`^I[A-Z]`)
)

func exportedName(s string) bool {
	for _, r := range s {
		return unicode.IsUpper(r)
	}
	return false
}

func stem(p string) string {
	b := path.Base(p)
	if i := strings.IndexByte(b, '.'); i > 0 {
		b = b[:i]
	}
	return b
}

func normSig(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "{"); i >= 0 {
		s = s[:i]
	}
	return strings.Join(strings.Fields(s), " ")
}

// declsIn extracts declarations from a list of diff lines for the given file.
func declsIn(file string, lines []string, hasInterface bool) []decl {
	var out []decl
	ext := strings.ToLower(path.Ext(file))
	for _, l := range lines {
		switch ext {
		case ".go":
			if m := goFunc.FindStringSubmatch(l); m != nil {
				key := m[2]
				if m[1] != "" {
					key = m[1] + "." + m[2]
				}
				out = append(out, decl{key, normSig(l), exportedName(m[2]) && (m[1] == "" || exportedName(m[1]))})
			} else if m := goType.FindStringSubmatch(l); m != nil {
				out = append(out, decl{m[1], normSig(l), exportedName(m[1])})
			}
		case ".cs", ".java":
			if m := csType.FindStringSubmatch(l); m != nil {
				out = append(out, decl{m[3], normSig(l), m[1] == "public" || m[1] == "protected" || (ext == ".java" && m[1] == "")})
			} else if m := csMethod.FindStringSubmatch(l); m != nil && !notRet[m[2]] && !strings.Contains(m[0], "=") {
				ifaceMember := m[1] == "" && hasInterface && strings.HasSuffix(strings.TrimSpace(l), ";")
				exp := m[1] == "public" || m[1] == "protected" || ifaceMember
				out = append(out, decl{stem(file) + "." + m[3], normSig(m[2] + " " + m[3] + "(" + m[4] + ")"), exp})
			}
		case ".ts", ".tsx", ".js", ".jsx", ".mjs":
			if m := tsExport.FindStringSubmatch(l); m != nil {
				out = append(out, decl{m[2], normSig(l), true})
			}
		case ".py":
			if m := pyClass.FindStringSubmatch(l); m != nil {
				out = append(out, decl{m[1], normSig(l), !strings.HasPrefix(m[1], "_")})
			} else if m := pyDef.FindStringSubmatch(l); m != nil {
				key := m[2]
				if m[1] != "" {
					key = stem(file) + "." + m[2]
				}
				out = append(out, decl{key, normSig(l), !strings.HasPrefix(m[2], "_")})
			}
		}
	}
	return out
}

// kv accumulates added/removed signatures per key for significance pairing across the whole diff.
type kv struct{ added, removed map[string]sigSet }

func newKV() *kv { return &kv{map[string]sigSet{}, map[string]sigSet{}} }
func (k *kv) add(m map[string]sigSet, key, sig string) {
	if m[key] == nil {
		m[key] = sigSet{}
	}
	m[key][sig] = true
}

// classify pairs removed and added signatures per key into surfaces.
func (k *kv) classify(kind string) []message.Surface {
	keys := map[string]bool{}
	for key := range k.added {
		keys[key] = true
	}
	for key := range k.removed {
		keys[key] = true
	}
	var out []message.Surface
	for key := range keys {
		a, r := k.added[key], k.removed[key]
		same := len(a) == len(r)
		if same {
			for s := range a {
				if !r[s] {
					same = false
				}
			}
		}
		switch {
		case len(a) > 0 && len(r) == 0:
			out = append(out, message.Surface{Kind: kind, Key: key, Change: "add", Sig: "additive", Origin: "detected"})
		case len(r) > 0 && len(a) == 0:
			out = append(out, message.Surface{Kind: kind, Key: key, Change: "remove", Sig: "breaking", Origin: "detected"})
		case !same:
			out = append(out, message.Surface{Kind: kind, Key: key, Change: "modify", Sig: "breaking", Origin: "detected"})
		}
		// same signature on both sides: moved or reformatted, internal
	}
	return out
}

var (
	routeAttr = regexp.MustCompile(`\[Http(Get|Post|Put|Patch|Delete)(?:\(\s*"([^"]*)"\s*\))?\]`)
	routeMap  = regexp.MustCompile(`\.Map(Get|Post|Put|Patch|Delete)\(\s*"([^"]+)"`)
	routeJS   = regexp.MustCompile(`\b(?:router|app|r|mux|e|api)\.(get|post|put|patch|delete)\(\s*['"]([^'"]+)['"]`)
	routeGo   = regexp.MustCompile(`Handle(?:Func)?\(\s*"(?:(GET|POST|PUT|PATCH|DELETE)\s+)?([^"]+)"`)
	sqlTable  = regexp.MustCompile("(?i)\\b(CREATE|ALTER|DROP)\\s+TABLE\\s+(?:IF\\s+(?:NOT\\s+)?EXISTS\\s+)?[\\[\"`]?(?:\\w+\\.)?[\\[\"`]?(\\w+)")
	sqlDropC  = regexp.MustCompile(`(?i)\bDROP\s+COLUMN\s+(?:IF\s+EXISTS\s+)?(\w+)`)
	sqlRename = regexp.MustCompile(`(?i)\bRENAME\s+(?:COLUMN|TO)\b`)
	efOp      = regexp.MustCompile(`migrationBuilder\.(DropTable|CreateTable|RenameTable|DropColumn|AddColumn|RenameColumn)\(\s*name:\s*"(\w+)"`)
	jsonKey   = regexp.MustCompile(`^\s*"([A-Za-z_][\w:.\-]*)"\s*:`)
	yamlKey   = regexp.MustCompile(`^\s*([A-Za-z_][\w.\-]*)\s*:`)
	envKey    = regexp.MustCompile(`^([A-Z][A-Z0-9_]{2,})=`)
	goDep     = regexp.MustCompile(`^\s*(?:require\s+)?([A-Za-z0-9][\w.\-]*\.[\w.\-]+/[\w./\-]+)\s+v(\d+)[\w.\-+]*`)
	npmDep    = regexp.MustCompile(`^\s*"(@?[\w./\-]+)"\s*:\s*"[\^~>=<\s]*(\d+)[^"]*"`)
	csDep     = regexp.MustCompile(`<Package(?:Reference|Version)\s+Include="([\w.\-]+)"[^>]*Version="(\d+)[^"]*"`)
	pyDep     = regexp.MustCompile(`^([A-Za-z0-9][\w.\-]*)\s*(?:==|>=|~=|<=)\s*(\d+)`)
	specDecl  = regexp.MustCompile(`^\s*(rpc|message|enum|service)\s+\w+`)
)

// routesIn finds route keys in lines.
func routesIn(lines []string) []string {
	var out []string
	for _, l := range lines {
		var method, p string
		switch {
		case routeAttr.MatchString(l):
			m := routeAttr.FindStringSubmatch(l)
			method, p = strings.ToUpper(m[1]), m[2]
		case routeMap.MatchString(l):
			m := routeMap.FindStringSubmatch(l)
			method, p = strings.ToUpper(m[1]), m[2]
		case routeJS.MatchString(l):
			m := routeJS.FindStringSubmatch(l)
			method, p = strings.ToUpper(m[1]), m[2]
		case routeGo.MatchString(l):
			m := routeGo.FindStringSubmatch(l)
			method, p = m[1], m[2]
			if method == "" {
				method = "ANY"
			}
		default:
			continue
		}
		if !strings.HasPrefix(p, "/") {
			p = "/" + p
		}
		out = append(out, method+" "+p)
	}
	return out
}

func isMigration(p string) bool {
	lp := strings.ToLower(p)
	return strings.HasSuffix(lp, ".sql") || strings.Contains(lp, "/migrations/") || strings.HasPrefix(lp, "migrations/") || strings.Contains(lp, "/migration/")
}

func isConfigFile(p string) (kind string, ok bool) {
	b := strings.ToLower(path.Base(p))
	switch {
	case strings.HasPrefix(b, "appsettings") && strings.HasSuffix(b, ".json"):
		return "json", true
	case b == ".env.example" || strings.HasSuffix(b, ".env.example"):
		return "env", true
	case (strings.HasSuffix(b, ".yml") || strings.HasSuffix(b, ".yaml")) && (strings.Contains(p, "config/") || strings.HasPrefix(b, "config") || strings.HasPrefix(b, "application")):
		return "yaml", true
	}
	return "", false
}

func infraClass(p string) string {
	b := path.Base(p)
	lp := strings.ToLower(p)
	switch {
	case b == ".gitlab-ci.yml" || strings.HasPrefix(lp, ".github/workflows/") || b == "azure-pipelines.yml" || b == "Jenkinsfile":
		return "ci"
	case strings.HasPrefix(b, "Dockerfile") || strings.HasPrefix(b, "docker-compose"):
		return "docker"
	case strings.HasSuffix(lp, ".tf") || strings.HasSuffix(lp, ".bicep"):
		return "iac"
	case (strings.Contains(lp, "helm/") || strings.Contains(lp, "charts/") || strings.Contains(lp, "k8s/") || strings.Contains(lp, "kubernetes/")) && (strings.HasSuffix(lp, ".yaml") || strings.HasSuffix(lp, ".yml")):
		return "k8s"
	}
	return ""
}

func specClass(p string) string {
	b := strings.ToLower(path.Base(p))
	switch {
	case strings.HasPrefix(b, "openapi") || strings.HasPrefix(b, "swagger"):
		return "openapi"
	case strings.HasSuffix(b, ".proto"):
		return "proto"
	case strings.HasSuffix(b, ".graphql") || strings.HasSuffix(b, ".gql"):
		return "graphql"
	}
	return ""
}

// Detect converts file diffs into surfaces. Denied paths must already have been filtered out.
func Detect(files []FileDiff, contents map[string]string) []message.Surface {
	symbols, routes, tables, configs, deps := newKV(), newKV(), newKV(), newKV(), newKV()
	var out []message.Surface
	depMajor := map[string][2]string{} // key -> [oldMajor, newMajor]

	for _, f := range files {
		if !Meaningful(f) {
			continue
		}
		fs := message.Surface{Kind: "file", Key: f.Path, Change: f.Status, Sig: "internal", Origin: "detected"}
		out = append(out, fs)

		iface := strings.Contains(contents[f.Path], "interface ") || ifaceName.MatchString(stem(f.Path))
		for _, d := range declsIn(f.Path, f.Added, iface) {
			if d.Exported {
				symbols.add(symbols.added, d.Key, d.Sig)
			}
		}
		for _, d := range declsIn(f.Path, f.Removed, iface) {
			if d.Exported {
				symbols.add(symbols.removed, d.Key, d.Sig)
			}
		}
		for _, r := range routesIn(f.Added) {
			routes.add(routes.added, r, "")
		}
		for _, r := range routesIn(f.Removed) {
			routes.add(routes.removed, r, "")
		}
		sqlish := isMigration(f.Path) || strings.HasSuffix(strings.ToLower(f.Path), ".cs")
		if isMigration(f.Path) && f.Status == "add" {
			out = append(out, message.Surface{Kind: "schema", Key: "migration:" + f.Path, Change: "add", Sig: "additive", Origin: "detected"})
		}
		if sqlish {
			scan := func(lines []string, into map[string]sigSet) {
				for _, l := range lines {
					if m := sqlTable.FindStringSubmatch(l); m != nil {
						switch strings.ToUpper(m[1]) {
						case "CREATE":
							mark(into, "table:"+m[2], "create")
						case "DROP":
							mark(into, "table:"+m[2], "drop")
						default:
							mark(into, "table:"+m[2], "alter")
						}
					}
					if m := sqlDropC.FindStringSubmatch(l); m != nil {
						mark(into, "column:"+m[1], "drop")
					}
					if sqlRename.MatchString(l) {
						if m := sqlTable.FindStringSubmatch(l); m != nil {
							mark(into, "table:"+m[2], "rename")
						}
					}
					if m := efOp.FindStringSubmatch(l); m != nil {
						key := "table:" + m[2]
						if strings.HasSuffix(m[1], "Column") {
							key = "column:" + m[2]
						}
						act := "alter"
						switch {
						case strings.HasPrefix(m[1], "Drop"):
							act = "drop"
						case strings.HasPrefix(m[1], "Rename"):
							act = "rename"
						case strings.HasPrefix(m[1], "Create"):
							act = "create"
						}
						mark(into, key, act)
					}
				}
			}
			scan(f.Added, tables.added)
			scan(f.Removed, tables.removed)
		}
		if ck, ok := isConfigFile(f.Path); ok {
			re := map[string]*regexp.Regexp{"json": jsonKey, "yaml": yamlKey, "env": envKey}[ck]
			pref := ""
			if ck == "env" {
				pref = "env:"
			}
			for _, l := range f.Added {
				if m := re.FindStringSubmatch(l); m != nil {
					configs.add(configs.added, pref+m[1], strings.TrimSpace(l))
				}
			}
			for _, l := range f.Removed {
				if m := re.FindStringSubmatch(l); m != nil {
					configs.add(configs.removed, pref+m[1], strings.TrimSpace(l))
				}
			}
		}
		base := strings.ToLower(path.Base(f.Path))
		var depRe *regexp.Regexp
		var depPrefix string
		switch {
		case base == "go.mod":
			depRe, depPrefix = goDep, "go:"
		case base == "package.json":
			depRe, depPrefix = npmDep, "npm:"
		case strings.HasSuffix(base, ".csproj") || base == "directory.packages.props" || strings.HasSuffix(base, ".props"):
			depRe, depPrefix = csDep, "nuget:"
		case strings.HasPrefix(base, "requirements") && strings.HasSuffix(base, ".txt"):
			depRe, depPrefix = pyDep, "pypi:"
		}
		if depRe != nil {
			for _, l := range f.Added {
				if m := depRe.FindStringSubmatch(l); m != nil {
					deps.add(deps.added, depPrefix+m[1], strings.TrimSpace(l))
					d := depMajor[depPrefix+m[1]]
					d[1] = m[2]
					depMajor[depPrefix+m[1]] = d
				}
			}
			for _, l := range f.Removed {
				if m := depRe.FindStringSubmatch(l); m != nil {
					deps.add(deps.removed, depPrefix+m[1], strings.TrimSpace(l))
					d := depMajor[depPrefix+m[1]]
					d[0] = m[2]
					depMajor[depPrefix+m[1]] = d
				}
			}
		}
		if c := infraClass(f.Path); c != "" {
			out = append(out, message.Surface{Kind: "infra", Key: c + ":" + f.Path, Change: f.Status, Sig: "additive", Origin: "detected"})
		}
		if c := specClass(f.Path); c != "" {
			sig := "additive"
			removedDecl, addedDecl := map[string]bool{}, map[string]bool{}
			for _, l := range f.Removed {
				if specDecl.MatchString(l) {
					removedDecl[strings.Join(strings.Fields(l), " ")] = true
				}
			}
			for _, l := range f.Added {
				if specDecl.MatchString(l) {
					addedDecl[strings.Join(strings.Fields(l), " ")] = true
				}
			}
			for r := range removedDecl {
				if !addedDecl[r] {
					sig = "breaking"
				}
			}
			out = append(out, message.Surface{Kind: "api-spec", Key: c + ":" + f.Path, Change: f.Status, Sig: sig, Origin: "detected"})
		}
	}

	out = append(out, symbols.classify("symbol")...)
	out = append(out, routes.classify("route")...)
	// tables: created/altered are additive, dropped/renamed are breaking
	for key := range union(tables.added, tables.removed) {
		a, r := tables.added[key], tables.removed[key]
		sig, change := "additive", "modify"
		switch {
		case a["drop"] || a["rename"] || r["create"] && !a["create"]:
			sig, change = "breaking", "remove"
		case a["create"]:
			change = "add"
		}
		out = append(out, message.Surface{Kind: "schema", Key: key, Change: change, Sig: sig, Origin: "detected"})
	}
	for _, s := range configs.classify("config") {
		if s.Change == "modify" { // a value changed but the key stayed
			s.Sig = "additive"
		}
		out = append(out, s)
	}
	for _, s := range deps.classify("dependency") {
		if s.Change == "modify" { // version bump: only a major change is breaking
			d := depMajor[s.Key]
			s.Sig = "additive"
			if d[0] != d[1] {
				s.Sig = "breaking"
			}
		}
		out = append(out, s)
	}
	return normalize(out)
}

func mark(into map[string]sigSet, key, act string) {
	if into[key] == nil {
		into[key] = sigSet{}
	}
	into[key][act] = true
}

func union(a, b map[string]sigSet) map[string]bool {
	u := map[string]bool{}
	for k := range a {
		u[k] = true
	}
	for k := range b {
		u[k] = true
	}
	return u
}

var sigRank = map[string]int{"breaking": 0, "additive": 1, "internal": 2}

// normalize validates keys against the wire grammar, removes duplicates and caps the list.
func normalize(in []message.Surface) []message.Surface {
	seen := map[string]bool{}
	var out []message.Surface
	for _, s := range in {
		if message.ValidSurface(s) != nil {
			continue
		}
		id := s.Kind + "\x00" + s.Key + "\x00" + s.Sig
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, s)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if sigRank[out[i].Sig] != sigRank[out[j].Sig] {
			return sigRank[out[i].Sig] < sigRank[out[j].Sig]
		}
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].Key < out[j].Key
	})
	if len(out) > message.MaxSurfaces {
		out = out[:message.MaxSurfaces]
	}
	return out
}
