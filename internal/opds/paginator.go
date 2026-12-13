package opds

type PagerInfo struct {
	First    int
	Last     int
	Prev     int
	Next     int
	NumPages int
	Current  int
}

func Pager(count, pageNum, maxItems int) PagerInfo {
	if pageNum < 1 {
		pageNum = 1
	}
	p := newPaginator(count, 0, pageNum, maxItems)
	return PagerInfo{
		First:    p.d1FirstPos,
		Last:     p.d1LastPos,
		Prev:     p.previousPageNumber,
		Next:     p.nextPageNumber,
		NumPages: p.numPages,
		Current:  pageNum,
	}
}

type paginator struct {
	d1FirstPos         int
	d1LastPos          int
	d2FirstPos         int
	d2LastPos          int
	numPages           int
	hasPrevious        bool
	hasNext            bool
	previousPageNumber int
	nextPageNumber     int
}

func newPaginator(d1Count, d2Count, pageNum, maxItems int) paginator {
	if pageNum < 1 {
		pageNum = 1
	}
	clamp := func(pos, count int) int {
		if pos < count {
			return pos
		}
		if count > 0 {
			return count - 1
		}
		return 0
	}
	var p paginator
	p.d1FirstPos = clamp(maxItems*(pageNum-1), d1Count)
	p.d1LastPos = clamp(maxItems*pageNum-1, d1Count)
	d2Max := maxItems - p.d1LastPos + p.d1FirstPos
	p.d2FirstPos = clamp(d2Max*(pageNum-1), d2Count)
	p.d2LastPos = clamp(d2Max*pageNum-1, d2Count)
	p.numPages = (d1Count + d2Count + maxItems - 1) / maxItems
	if p.numPages < 1 {
		p.numPages = 1
	}
	p.hasPrevious = pageNum > 1
	p.hasNext = pageNum < p.numPages
	p.previousPageNumber = pageNum - 1
	if p.previousPageNumber < 1 {
		p.previousPageNumber = 1
	}
	p.nextPageNumber = pageNum + 1
	if p.nextPageNumber > p.numPages {
		p.nextPageNumber = p.numPages
	}
	return p
}

func sliceBounds(length, first, last int) (int, int) {
	if length == 0 {
		return 0, 0
	}
	if first > length {
		first = length
	}
	if last >= length {
		last = length - 1
	}
	return first, last + 1
}

type catalogPaginator struct {
	childFirst         int
	childLast          int
	bookFirst          int
	bookLast           int
	numPages           int
	hasPrevious        bool
	hasNext            bool
	previousPageNumber int
	nextPageNumber     int
}

func newCatalogPaginator(childCount, bookCount, pageNum, maxItems int) catalogPaginator {
	if pageNum < 1 {
		pageNum = 1
	}
	if maxItems < 1 {
		maxItems = 1
	}
	total := childCount + bookCount
	numPages := (total + maxItems - 1) / maxItems
	if numPages < 1 {
		numPages = 1
	}
	start := maxItems * (pageNum - 1)
	if start > total {
		start = total
	}
	end := start + maxItems
	if end > total {
		end = total
	}
	childFirst := start
	if childFirst > childCount {
		childFirst = childCount
	}
	childLast := end
	if childLast > childCount {
		childLast = childCount
	}
	bookFirst := start - childCount
	if bookFirst < 0 {
		bookFirst = 0
	}
	bookLast := end - childCount
	if bookLast < 0 {
		bookLast = 0
	}
	if bookLast > bookCount {
		bookLast = bookCount
	}
	prev := pageNum - 1
	if prev < 1 {
		prev = 1
	}
	next := pageNum + 1
	if next > numPages {
		next = numPages
	}
	return catalogPaginator{
		childFirst:         childFirst,
		childLast:          childLast,
		bookFirst:          bookFirst,
		bookLast:           bookLast,
		numPages:           numPages,
		hasPrevious:        pageNum > 1,
		hasNext:            pageNum < numPages,
		previousPageNumber: prev,
		nextPageNumber:     next,
	}
}
