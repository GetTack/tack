package tui

// style est le rôle d'un texte ; palette lui donne ses couleurs.
type style int

const (
	plain style = iota
	bold
	dim
	edge
	blue
	good
	bad
	warn
	violet
	white
	key
	alert
	relief1
	relief2
)

// palette associe à chaque style sa séquence SGR. Le texte courant garde la
// couleur du terminal : il reste lisible même si le fond est mal détecté.
type palette struct {
	styles   [relief2 + 1]string
	selected string
}

var darkPalette = palette{
	styles: [...]string{
		plain: "", bold: "\x1b[1m", dim: fg("150;147;139"), edge: fg("98;98;110"), blue: fg("134;183;255"),
		good: fg("143;226;176"), bad: fg("255;122;103"), warn: fg("255;208;138"), violet: fg("201;168;255"), white: fg("255;255;255"),
		key: "\x1b[1m" + fg("12;12;14") + bg("134;183;255"), alert: "\x1b[1m" + fg("12;12;14") + bg("255;122;103"), relief1: fg("71;71;77"), relief2: fg("95;127;176"),
	},
	selected: bg("29;44;68"),
}

var lightPalette = palette{
	styles: [...]string{
		plain: "", bold: "\x1b[1m", dim: fg("98;98;104"), edge: fg("160;160;170"), blue: fg("20;86;184"),
		good: fg("20;112;60"), bad: fg("184;40;24"), warn: fg("138;84;0"), violet: fg("110;60;190"), white: fg("0;0;0"),
		key: "\x1b[1m" + fg("255;255;255") + bg("20;86;184"), alert: "\x1b[1m" + fg("255;255;255") + bg("184;40;24"), relief1: fg("205;205;212"), relief2: fg("140;165;205"),
	},
	selected: bg("214;228;250"),
}

func fg(rgb string) string { return "\x1b[38;2;" + rgb + "m" }
func bg(rgb string) string { return "\x1b[48;2;" + rgb + "m" }

func (p palette) sgr(s style, selected bool) string {
	if selected && s != key && s != alert {
		return p.styles[s] + p.selected
	}
	return p.styles[s]
}
