package covers

import "testing"

func TestFirstImgSrc(t *testing.T) {
	cases := []struct {
		name string
		data string
		want string
		ok   bool
	}{
		{"plain", `<html><body><img src="images/cover.jpg"></body></html>`, "images/cover.jpg", true},
		{"skip empty src", `<html><img src=""><img src="a.jpg"></html>`, "a.jpg", true},
		{"first wins", `<html><img src="a.jpg"><img src="b.jpg"></html>`, "a.jpg", true},
		{"no img", `<html><body><p>text</p></body></html>`, "", false},
		{"empty", ``, "", false},
		{"garbage", `<<<>>>`, "", false},
		{"unclosed", `<html><img src="a.jpg"`, "", false},
		{"self closed", `<html><img src="a.jpg"/></html>`, "a.jpg", true},
		{"prefixed tag", `<html><ns:img src="a.jpg"/></html>`, "a.jpg", true},
		{"image tag ignored", `<html><image src="a.jpg"/></html>`, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := firstImgSrc([]byte(tc.data))
			if got != tc.want || ok != tc.ok {
				t.Errorf("firstImgSrc(%q) = %q, %v; want %q, %v", tc.data, got, ok, tc.want, tc.ok)
			}
		})
	}
}
