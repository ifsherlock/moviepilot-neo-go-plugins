package hyrule

import (
	"bytes"
	"strings"
	"testing"
)

func TestPairedDefaultMarkAndUnmarkBothHalves(t *testing.T) {
	for _, tc := range []struct {
		name, stem, selected string
		enabled              bool
		want                 string
	}{
		{"mark idx", "Film.chs", ".idx", true, "Film.chs.default"},
		{"mark sub", "Film.chs", ".sub", true, "Film.chs.default"},
		{"unmark idx", "Film.chs.default", ".idx", false, "Film.chs"},
		{"unmark sub", "Film.chs.default", ".sub", false, "Film.chs"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, b := newPairedService(t, map[string][]byte{"/media/" + tc.stem + ".idx": pairedIDX, "/media/" + tc.stem + ".sub": pairedSUB})
			resp := callPairedMutation(t, s.markDefault, mutationRequest{Media: pairedMedia, Path: "/media/" + tc.stem + tc.selected, Default: tc.enabled})
			if resp.Code != 200 {
				t.Fatalf("%d %s", resp.Code, resp.Body.String())
			}
			if len(b.renames) != 2 || !bytes.Equal(b.files["/media/"+tc.want+".idx"], pairedIDX) || !bytes.Equal(b.files["/media/"+tc.want+".sub"], pairedSUB) {
				t.Fatalf("only one half renamed: %#v", b.files)
			}
		})
	}
}

func TestPairedDefaultClearsPreviousGroup(t *testing.T) {
	s, b := newPairedService(t, map[string][]byte{"/media/Film.chs.idx": pairedIDX, "/media/Film.chs.sub": pairedSUB, "/media/Film.eng.default.idx": pairedIDX, "/media/Film.eng.default.sub": pairedSUB})
	resp := callPairedMutation(t, s.markDefault, mutationRequest{Media: pairedMedia, Path: "/media/Film.chs.idx", Default: true})
	if resp.Code != 200 || len(b.renames) != 4 {
		t.Fatalf("%d %s, operations=%#v", resp.Code, resp.Body.String(), b.renames)
	}
	for _, file := range []string{"Film.chs.default.idx", "Film.chs.default.sub", "Film.eng.idx", "Film.eng.sub"} {
		if _, ok := b.files["/media/"+file]; !ok {
			t.Fatal("missing " + file)
		}
	}
}

func TestPairedDefaultPreflightRejectsCollisions(t *testing.T) {
	for _, collision := range []string{"Film.chs.default", "Film.chs.DEFAULT"} {
		t.Run(collision, func(t *testing.T) {
			files := map[string][]byte{"/media/Film.chs.idx": pairedIDX, "/media/Film.chs.sub": pairedSUB, "/media/" + collision + ".idx": pairedIDX, "/media/" + collision + ".sub": pairedSUB}
			s, b := newPairedService(t, files)
			resp := callPairedMutation(t, s.markDefault, mutationRequest{Media: pairedMedia, Path: "/media/Film.chs.idx", Default: true})
			if resp.Code != 409 || !strings.Contains(resp.Body.String(), "重名") || len(b.renames) != 0 || len(b.files) != 4 {
				t.Fatalf("collision mutated files: %d %s, calls=%#v", resp.Code, resp.Body.String(), b.renames)
			}
		})
	}
	s, b := newPairedService(t, map[string][]byte{"/media/Film.chs.default.srt": []byte("one"), "/media/Film.default.chs.srt": []byte("two"), "/media/Film.fre.srt": []byte("selected")})
	resp := callPairedMutation(t, s.markDefault, mutationRequest{Media: pairedMedia, Path: "/media/Film.fre.srt", Default: true})
	if resp.Code != 409 || len(b.renames) != 0 {
		t.Fatalf("planned duplicate not rejected: %d %s", resp.Code, resp.Body.String())
	}
}

func TestPairedTextSUBStaysStandalone(t *testing.T) {
	text := []byte("{1}{1}25\n{25}{50}字幕")
	for _, operation := range []string{"default", "delete"} {
		t.Run(operation, func(t *testing.T) {
			s, b := newPairedService(t, map[string][]byte{"/media/Film.chs.idx": pairedIDX, "/media/Film.chs.sub": text})
			handler := s.markDefault
			if operation == "delete" {
				handler = s.deleteSubtitle
			}
			resp := callPairedMutation(t, handler, mutationRequest{Media: pairedMedia, Path: "/media/Film.chs.sub", Default: true})
			if resp.Code != 200 {
				t.Fatalf("%d %s", resp.Code, resp.Body.String())
			}
			if !bytes.Equal(b.files["/media/Film.chs.idx"], pairedIDX) {
				t.Fatal("text .sub changed an unrelated IDX")
			}
			if operation == "default" {
				if len(b.renames) != 1 || !bytes.Equal(b.files["/media/Film.chs.default.sub"], text) {
					t.Fatal(b.renames)
				}
			} else if len(b.deletes) != 1 {
				t.Fatal(b.deletes)
			}
		})
	}
}

func TestPairedDeleteVerifiesBothHalvesFirst(t *testing.T) {
	for _, ext := range []string{".idx", ".sub"} {
		t.Run(ext, func(t *testing.T) {
			s, b := newPairedService(t, map[string][]byte{"/media/Film.chs.idx": pairedIDX, "/media/Film.chs.sub": pairedSUB})
			resp := callPairedMutation(t, s.deleteSubtitle, mutationRequest{Media: pairedMedia, Path: "/media/Film.chs" + ext})
			if resp.Code != 200 || len(b.files) != 0 || len(b.deletes) != 2 || b.deletes[0].Path != "/media/Film.chs.idx" {
				t.Fatalf("delete failed: %d %s %#v", resp.Code, resp.Body.String(), b.deletes)
			}
		})
	}
}

func TestPairedMutationsRejectMissingOrInvalidCompanion(t *testing.T) {
	for _, operation := range []string{"default", "delete"} {
		for _, scenario := range []string{"missing sub", "missing idx", "text sub", "unreadable"} {
			t.Run(operation+"/"+scenario, func(t *testing.T) {
				files := map[string][]byte{"/media/Film.chs.idx": pairedIDX, "/media/Film.chs.sub": pairedSUB}
				selected := ".idx"
				switch scenario {
				case "missing sub":
					delete(files, "/media/Film.chs.sub")
				case "missing idx":
					delete(files, "/media/Film.chs.idx")
					selected = ".sub"
				case "text sub":
					files["/media/Film.chs.sub"] = []byte("{1}{1}25\n{25}{50}text")
				}
				s, b := newPairedService(t, files)
				if scenario == "unreadable" {
					b.readFailure = "/media/Film.chs.sub"
				}
				handler := s.markDefault
				if operation == "delete" {
					handler = s.deleteSubtitle
				}
				resp := callPairedMutation(t, handler, mutationRequest{Media: pairedMedia, Path: "/media/Film.chs" + selected, Default: true})
				if resp.Code < 400 || len(b.deletes) != 0 || len(b.renames) != 0 {
					t.Fatalf("mutated before full preflight: %d %s", resp.Code, resp.Body.String())
				}
			})
		}
	}
}

func TestPairedMutationsRespectHostRejection(t *testing.T) {
	for _, operation := range []string{"default", "delete"} {
		t.Run(operation, func(t *testing.T) {
			s, b := newPairedService(t, map[string][]byte{"/media/Film.chs.idx": pairedIDX, "/media/Film.chs.sub": pairedSUB})
			b.rejectRename = true
			b.rejectDelete = true
			handler := s.markDefault
			if operation == "delete" {
				handler = s.deleteSubtitle
			}
			resp := callPairedMutation(t, handler, mutationRequest{Media: pairedMedia, Path: "/media/Film.chs.idx", Default: true})
			if resp.Code < 400 || len(b.files) != 2 || !strings.Contains(resp.Body.String(), "rejected") {
				t.Fatalf("host rejection reported success: %d %s", resp.Code, resp.Body.String())
			}
		})
	}
}

func TestPairedDefaultPreservesMediaTitleAndOtherDefault(t *testing.T) {
	media := pairedMedia
	media.Path = "/media/Default.Film.mkv"
	s, b := newPairedService(t, map[string][]byte{"/media/Default.Film.chs.default.idx": pairedIDX, "/media/Default.Film.chs.default.sub": pairedSUB, "/media/Default.Film.eng.default.srt": []byte("other default")})
	resp := callPairedMutation(t, s.markDefault, mutationRequest{Media: media, Path: "/media/Default.Film.chs.default.sub", Default: false})
	if resp.Code != 200 || len(b.renames) != 2 || !bytes.Equal(b.files["/media/Default.Film.chs.idx"], pairedIDX) || string(b.files["/media/Default.Film.eng.default.srt"]) != "other default" {
		t.Fatalf("%d %s %#v", resp.Code, resp.Body.String(), b.files)
	}
}

func TestPairedMutationsRejectAmbiguousCompanion(t *testing.T) {
	for _, operation := range []string{"default", "delete"} {
		t.Run(operation, func(t *testing.T) {
			s, b := newPairedService(t, map[string][]byte{"/media/Film.chs.idx": pairedIDX, "/media/Film.chs.sub": pairedSUB, "/media/Film.chs.SUB": pairedSUB})
			handler := s.markDefault
			if operation == "delete" {
				handler = s.deleteSubtitle
			}
			resp := callPairedMutation(t, handler, mutationRequest{Media: pairedMedia, Path: "/media/Film.chs.idx", Default: true})
			if resp.Code != 409 || len(b.renames) != 0 || len(b.deletes) != 0 {
				t.Fatalf("ambiguous pair mutated files: %d %s", resp.Code, resp.Body.String())
			}
		})
	}
}
