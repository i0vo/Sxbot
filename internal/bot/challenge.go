package bot

import (
	"bytes"
	crand "crypto/rand"
	"embed"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math/rand/v2"
	"strconv"
)

//go:embed emoji/*.png emoji/LICENSE-GRAPHICS
var verifyEmoji embed.FS

type challenge struct {
	Question string
	Options  []string
	Correct  int
	Image    []byte
}

func verifyRandom() (*rand.Rand, error) {
	var seed [32]byte
	if _, err := crand.Read(seed[:]); err != nil {
		return nil, err
	}
	return rand.New(rand.NewChaCha8(seed)), nil
}

func newChallenge(mode string, r *rand.Rand) (challenge, error) {
	c := challenge{Options: make([]string, 0, 5)}
	answer := ""
	switch mode {
	case "math":
		a, b := r.IntN(30)+1, r.IntN(12)+1
		op, result := "+", a+b
		switch r.IntN(4) {
		case 1:
			op, result = "−", a-b
		case 2:
			op, result = "×", a*b
		case 3:
			a *= b
			op, result = "÷", a/b
		}
		c.Question = fmt.Sprintf("%d %s %d = ?", a, op, b)
		answer = strconv.Itoa(result)
		c.Options = append(c.Options, answer)
		for len(c.Options) < 5 {
			value := strconv.Itoa(result + r.IntN(25) - 12)
			if !containsOption(c.Options, value) {
				c.Options = append(c.Options, value)
			}
		}
	case "code":
		c.Question = "请选择图片中的验证码"
		answer = verifyCode(r)
		c.Options = append(c.Options, answer)
		for len(c.Options) < 5 {
			value := verifyCode(r)
			if !containsOption(c.Options, value) {
				c.Options = append(c.Options, value)
			}
		}
		var err error
		c.Image, err = codeImage(answer, r)
		if err != nil {
			return c, err
		}
	case "grid":
		c.Question = "请选择九宫格内出现最多的表情"
		c.Options = []string{"❤️", "⭐", "🌙", "☀️", "💎"}
		winner := r.IntN(5)
		answer = c.Options[winner]
		cells := []int{winner, winner, winner}
		for i := 0; i < 5; i++ {
			if i != winner {
				cells = append(cells, i)
			}
		}
		cells = append(cells, (winner+1)%5, (winner+2)%5)
		r.Shuffle(len(cells), func(i, j int) { cells[i], cells[j] = cells[j], cells[i] })
		var err error
		c.Image, err = gridImage(cells)
		if err != nil {
			return c, err
		}
	default:
		return c, fmt.Errorf("unknown verification mode %q", mode)
	}
	r.Shuffle(len(c.Options), func(i, j int) { c.Options[i], c.Options[j] = c.Options[j], c.Options[i] })
	for i, v := range c.Options {
		if v == answer {
			c.Correct = i
		}
	}
	return c, nil
}

func containsOption(options []string, value string) bool {
	for _, option := range options {
		if option == value {
			return true
		}
	}
	return false
}

func verifyCode(r *rand.Rand) string {
	const letters = "ABCDEFGHJKLMNPQRSTUVWXYZ"
	const digits = "23456789"
	const alphabet = letters + digits
	code := []byte{letters[r.IntN(len(letters))], digits[r.IntN(len(digits))], 0, 0, 0, 0}
	for i := 2; i < len(code); i++ {
		code[i] = alphabet[r.IntN(len(alphabet))]
	}
	r.Shuffle(len(code), func(i, j int) { code[i], code[j] = code[j], code[i] })
	return string(code)
}

func gridImage(cells []int) ([]byte, error) {
	names := []string{"2764", "2b50", "1f319", "2600", "1f48e"}
	icons := make([]image.Image, len(names))
	for i, name := range names {
		data, err := verifyEmoji.ReadFile("emoji/" + name + ".png")
		if err != nil {
			return nil, err
		}
		icons[i], err = png.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
	}
	canvas := image.NewRGBA(image.Rect(0, 0, 300, 300))
	draw.Draw(canvas, canvas.Bounds(), image.NewUniform(color.RGBA{246, 248, 251, 255}), image.Point{}, draw.Src)
	for i, v := range cells {
		x, y := i%3*100, i/3*100
		draw.Draw(canvas, image.Rect(x+3, y+3, x+97, y+97), image.White, image.Point{}, draw.Src)
		draw.Draw(canvas, image.Rect(x+14, y+14, x+86, y+86), icons[v], image.Point{}, draw.Over)
	}
	var data bytes.Buffer
	err := png.Encode(&data, canvas)
	return data.Bytes(), err
}

// 固定点阵随二进制分发，不依赖服务器安装字体。
var codeGlyphs = map[byte][7]string{
	'A': {"01110", "10001", "10001", "11111", "10001", "10001", "10001"},
	'B': {"11110", "10001", "10001", "11110", "10001", "10001", "11110"},
	'C': {"01111", "10000", "10000", "10000", "10000", "10000", "01111"},
	'D': {"11110", "10001", "10001", "10001", "10001", "10001", "11110"},
	'E': {"11111", "10000", "10000", "11110", "10000", "10000", "11111"},
	'F': {"11111", "10000", "10000", "11110", "10000", "10000", "10000"},
	'G': {"01111", "10000", "10000", "10111", "10001", "10001", "01111"},
	'H': {"10001", "10001", "10001", "11111", "10001", "10001", "10001"},
	'J': {"00111", "00010", "00010", "00010", "00010", "10010", "01100"},
	'K': {"10001", "10010", "10100", "11000", "10100", "10010", "10001"},
	'L': {"10000", "10000", "10000", "10000", "10000", "10000", "11111"},
	'M': {"10001", "11011", "10101", "10101", "10001", "10001", "10001"},
	'N': {"10001", "11001", "11001", "10101", "10011", "10011", "10001"},
	'P': {"11110", "10001", "10001", "11110", "10000", "10000", "10000"},
	'Q': {"01110", "10001", "10001", "10001", "10101", "10010", "01101"},
	'R': {"11110", "10001", "10001", "11110", "10100", "10010", "10001"},
	'S': {"01111", "10000", "10000", "01110", "00001", "00001", "11110"},
	'T': {"11111", "00100", "00100", "00100", "00100", "00100", "00100"},
	'U': {"10001", "10001", "10001", "10001", "10001", "10001", "01110"},
	'V': {"10001", "10001", "10001", "10001", "10001", "01010", "00100"},
	'W': {"10001", "10001", "10001", "10101", "10101", "10101", "01010"},
	'X': {"10001", "10001", "01010", "00100", "01010", "10001", "10001"},
	'Y': {"10001", "10001", "01010", "00100", "00100", "00100", "00100"},
	'Z': {"11111", "00001", "00010", "00100", "01000", "10000", "11111"},
	'2': {"01110", "10001", "00001", "00010", "00100", "01000", "11111"},
	'3': {"11110", "00001", "00001", "01110", "00001", "00001", "11110"},
	'4': {"00010", "00110", "01010", "10010", "11111", "00010", "00010"},
	'5': {"11111", "10000", "10000", "11110", "00001", "00001", "11110"},
	'6': {"01110", "10000", "10000", "11110", "10001", "10001", "01110"},
	'7': {"11111", "00001", "00010", "00100", "01000", "01000", "01000"},
	'8': {"01110", "10001", "10001", "01110", "10001", "10001", "01110"},
	'9': {"01110", "10001", "10001", "01111", "00001", "00001", "01110"},
}

func codeImage(code string, r *rand.Rand) ([]byte, error) {
	canvas := image.NewRGBA(image.Rect(0, 0, 340, 110))
	draw.Draw(canvas, canvas.Bounds(), image.NewUniform(color.RGBA{245, 248, 252, 255}), image.Point{}, draw.Src)
	for n := 0; n < 160; n++ {
		canvas.Set(r.IntN(340), r.IntN(110), color.RGBA{160, 180, 200, 255})
	}
	for i, ch := range []byte(code) {
		glyph, ok := codeGlyphs[ch]
		if !ok {
			return nil, fmt.Errorf("missing captcha glyph %q", ch)
		}
		x, y := 18+i*52, 22+r.IntN(15)
		ink := image.NewUniform(color.RGBA{uint8(20 + r.IntN(55)), uint8(30 + r.IntN(55)), uint8(50 + r.IntN(65)), 255})
		for row, line := range glyph {
			for col, pixel := range line {
				if pixel == '1' {
					draw.Draw(canvas, image.Rect(x+col*7, y+row*7, x+(col+1)*7, y+(row+1)*7), ink, image.Point{}, draw.Src)
				}
			}
		}
	}
	var data bytes.Buffer
	err := png.Encode(&data, canvas)
	return data.Bytes(), err
}
