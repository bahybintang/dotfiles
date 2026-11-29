package ui

// Catppuccin Mocha.
const (
	Rosewater = "f5e0dc"
	Flamingo  = "f2cdcd"
	Mauve     = "cba6f7"
	Red       = "f38ba8"
	Peach     = "fab387"
	Yellow    = "f9e2af"
	Green     = "a6e3a1"
	Teal      = "94e2d5"
	Sky       = "89dceb"
	Blue      = "89b4fa"
	Lavender  = "b4befe"
	Text      = "cdd6f4"
	Subtext1  = "bac2de"
	Subtext0  = "a6adc8"
	Overlay2  = "9399b2"
	Overlay1  = "7f849c"
	Overlay0  = "6c7086"
	Surface2  = "585b70"
	Surface1  = "45475a"
	Surface0  = "313244"
	Base      = "1e1e2e"
	Mantle    = "181825"
	Crust     = "11111b"

	// Not in the palette: hover sits between mantle and surface0; the flash
	// tints are mantle mixed with green / peach.
	hoverBg      = "242436"
	flashDoneBg  = "26352f"
	flashAttnBg  = "3a2c26"
	spinnerChars = "⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏"
)

var spinner = []rune(spinnerChars)

func rgb(hex string) (r, g, b int) {
	v := 0
	for _, c := range hex {
		v <<= 4
		switch {
		case c >= '0' && c <= '9':
			v |= int(c - '0')
		case c >= 'a' && c <= 'f':
			v |= int(c-'a') + 10
		case c >= 'A' && c <= 'F':
			v |= int(c-'A') + 10
		}
	}
	return v >> 16 & 0xff, v >> 8 & 0xff, v & 0xff
}
