package providers

import "testing"

func TestReleaseTags(t *testing.T) {
	for in, want := range map[string]string{
		`/mnt/media/Secret Folder/Some.Movie.2024.2160p.NF.WEB-DL.DDP5.1.Atmos.DV.H.265-GRP.mkv`: "2160p.NF.WEB-DL.DDP5.1.Atmos.DV.H.265-GRP",
		`D:\Movies\Remux (2020) {tmdb-123} [IMAX][Bluray-1080p][DTS-HD MA 5.1].mkv`:              "[IMAX][Bluray-1080p][DTS-HD MA 5.1]",
		"/tv/Show/Show - S01E02 - The IMAX Atmos One [WEBDL-1080p][EAC3 5.1].mkv":                "WEBDL-1080p][EAC3 5.1]",
		"/tv/Show.2019.S01E02.Title.AMZN.WEB-DL_x265.mkv":                                        "AMZN.WEB-DL.x265",
		"/tv/Show/Show - S01E02 - Atmos.mkv":                                                     "",
		"/movies/Movie (2020)/Movie (2020).mkv":                                                  "",
		"/movies/Some Atmos Movie.mkv":                                                           "",
		"/movies/Movie.1080p.BluRay.x264.mkv":                                                    "1080p.BluRay.x264",
		"":                                                                                       "",
	} {
		if got := ReleaseTags(in); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}
