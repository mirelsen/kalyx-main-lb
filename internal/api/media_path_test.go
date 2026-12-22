package api

import "testing"

func TestXtreamMediaPathHasPriorityForUsernameWithTwoDots(t *testing.T) {
	if !xtreamMediaPathHasPriority("/series/Coco.Santander.Pers/secret/504901001.mp4", "series") {
		t.Fatal("series username with two dots should use credentials first")
	}
	if !xtreamMediaPathHasPriority("/movie/Coco.Santander.Pers/secret/11311.mp4", "movie") {
		t.Fatal("movie username with two dots should use credentials first")
	}
}

func TestXtreamMediaPathHasPriorityLeavesJWTPathsAlone(t *testing.T) {
	jwt := "aaa.bbb.ccc"
	if xtreamMediaPathHasPriority("/movie/"+jwt+"/11311.mp4", "movie") {
		t.Fatal("three-part JWT movie path should stay on the token route")
	}
	if xtreamMediaPathHasPriority("/series/"+jwt+"/504901001/episode", "series") {
		t.Fatal("JWT marker path should stay on the token route")
	}
	if xtreamMediaPathHasPriority("/movie/"+jwt+"/11311/film", "movie") {
		t.Fatal("JWT film marker path should stay on the token route")
	}
}
