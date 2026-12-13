package opds

import "testing"

func TestPaginatorNumPages(t *testing.T) {
	cases := []struct {
		count, max, want int
	}{
		{0, 30, 1},
		{1, 30, 1},
		{29, 30, 1},
		{30, 30, 1},
		{31, 30, 2},
		{59, 30, 2},
		{60, 30, 2},
		{61, 30, 3},
		{2, 2, 1},
		{4, 2, 2},
		{5, 2, 3},
	}
	for _, c := range cases {
		p := newPaginator(c.count, 0, 1, c.max)
		if p.numPages != c.want {
			t.Errorf("newPaginator(%d, 0, 1, %d).numPages = %d, want %d", c.count, c.max, p.numPages, c.want)
		}
		last := newPaginator(c.count, 0, c.want, c.max)
		if last.hasNext {
			t.Errorf("count=%d max=%d: last page %d must not have next", c.count, c.max, c.want)
		}
		if c.count > c.max && !p.hasNext {
			t.Errorf("count=%d max=%d: page 1 must have next", c.count, c.max)
		}
	}
}
