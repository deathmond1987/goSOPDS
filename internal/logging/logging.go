// Package logging задаёт единый формат строк лога goSOPDS:
//
//	[component] LEVEL HH:MM:SS сообщение key=value ...
//
// Атрибут component уходит в префикс и не дублируется в хвосте строки.
package logging

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	// componentKey — атрибут атрибуции источника.
	componentKey = "component"
	// timeLayout — время без даты: дату и префикс контейнера проставляет docker logs.
	timeLayout = "15:04:05"
	// noComponent — заглушка для записей без атрибуции.
	noComponent = "-"
	// bufGrow — стартовая ёмкость буфера строки лога.
	bufGrow = 128
)

// std — логгер процесса. Инициализируется при импорте пакета, поэтому
// пакетные переменные вида logging.Component("x") получают его гарантированно,
// в отличие от slog.Default(), который до Install() отдаёт стандартный обработчик.
var std = New(os.Stderr)

// L возвращает логгер процесса.
func L() *slog.Logger { return std }

// Component возвращает логгер процесса с атрибуцией по источнику.
func Component(component string) *slog.Logger { return std.With(componentKey, component) }

// Discard возвращает логгер-заглушку для вызовов без логгера.
func Discard() *slog.Logger { return New(io.Discard) }

// Install подставляет наш обработчик в slog.Default(), чтобы логи библиотек
// (telebot, converter и всё, что берёт slog.Default() при первом вызове) шли в том же формате.
func Install() { slog.SetDefault(std) }

// New создаёт логгер с обработчиком goSOPDS.
func New(out io.Writer, opts ...slog.HandlerOptions) *slog.Logger {
	h := &handler{w: out}
	if len(opts) > 0 {
		h.opts = opts[0]
	}
	return slog.New(h)
}

type handler struct {
	w     io.Writer
	opts  slog.HandlerOptions
	group []string
	attrs []slog.Attr
}

var _ slog.Handler = (*handler)(nil)

func (h *handler) Enabled(_ context.Context, level slog.Level) bool {
	if h.opts.Level == nil {
		return level >= slog.LevelInfo
	}
	return level >= h.opts.Level.Level()
}

func (h *handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	return &handler{w: h.w, opts: h.opts, group: h.group, attrs: append(slices.Clone(h.attrs), attrs...)}
}

func (h *handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	return &handler{w: h.w, opts: h.opts, group: append(slices.Clone(h.group), name), attrs: h.attrs}
}

func (h *handler) Handle(_ context.Context, rec slog.Record) error {
	var b strings.Builder
	b.Grow(bufGrow)

	b.WriteByte('[')
	b.WriteString(component(h.attrs, rec))
	b.WriteString("] ")
	b.WriteString(rec.Level.String())
	b.WriteByte(' ')
	b.WriteString(rec.Time.Format(timeLayout))

	var parts []string
	collect(&parts, h.group, h.opts, h.attrs, true)
	rec.Attrs(func(a slog.Attr) bool {
		collect(&parts, h.group, h.opts, []slog.Attr{a}, true)
		return true
	})
	if len(parts) > 0 {
		b.WriteByte(' ')
		b.WriteString(rec.Message)
		b.WriteByte(' ')
		b.WriteString(strings.Join(parts, " "))
	} else {
		b.WriteByte(' ')
		b.WriteString(rec.Message)
	}

	b.WriteByte('\n')
	_, err := h.w.Write([]byte(b.String()))
	return err
}

// collect кладёт атрибуты в parts как key=value; dropComponent вырезает атрибут атрибуции.
func collect(parts *[]string, group []string, opts slog.HandlerOptions, attrs []slog.Attr, dropComponent bool) {
	for _, a := range attrs {
		if dropComponent && len(group) == 0 && a.Key == componentKey {
			continue
		}
		if opts.ReplaceAttr != nil {
			if a = opts.ReplaceAttr(group, a); a.Equal(slog.Attr{}) {
				continue
			}
		}
		if a.Value.Kind() == slog.KindGroup {
			collect(parts, append(slices.Clone(group), a.Key), opts, a.Value.Group(), dropComponent)
			continue
		}
		key := a.Key
		if len(group) > 0 {
			key = strings.Join(group, ".") + "." + key
		}
		*parts = append(*parts, key+"="+formatValue(a.Value))
	}
}

func component(bound []slog.Attr, rec slog.Record) string {
	comp := ""
	for _, a := range bound {
		if a.Key == componentKey && a.Value.Kind() == slog.KindString {
			comp = a.Value.String()
		}
	}
	rec.Attrs(func(a slog.Attr) bool {
		if a.Key == componentKey && a.Value.Kind() == slog.KindString {
			comp = a.Value.String()
			return false
		}
		return true
	})
	if comp == "" {
		return noComponent
	}
	return comp
}

func formatValue(v slog.Value) string {
	switch v.Kind() {
	case slog.KindString:
		return quote(v.String())
	case slog.KindTime:
		return v.Time().Format(time.RFC3339)
	case slog.KindDuration:
		return v.Duration().String()
	case slog.KindLogValuer:
		lv := v.LogValuer()
		if lv == nil {
			return "[]"
		}
		return formatValue(lv.LogValue())
	default:
		return quote(fmt.Sprint(v.Any()))
	}
}

// quote кавычит значение, если в нём есть пробелы, кавычки или управляющие символы.
func quote(s string) string {
	if s == "" {
		return `""`
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case strings.ContainsRune("._-/:@+=%", r):
		default:
			return strconv.Quote(s)
		}
	}
	return s
}
