package main

import (
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/estemobs/EduSync-AD/internal/ad"
)

// cmdPhotos handles the commands related to the ID photos (M12).
func cmdPhotos(args []string, stdout, _ io.Writer) error {
	if len(args) == 0 {
		return &codeSortie{code: 2, err: errors.New("missing subcommand: simulate or execute")}
	}
	switch args[0] {
	case "simulate":
		return cmdPhotosSimulate(args[1:], stdout)
	case "execute":
		return cmdPhotosExecute(args[1:], stdout)
	default:
		return &codeSortie{code: 2, err: fmt.Errorf("unknown subcommand %q (expected: simulate | execute)", args[0])}
	}
}

// cmdPhotosSimulate simulates applying a photo (without an AD write).
func cmdPhotosSimulate(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("photos simulate", flag.ContinueOnError)
	userDN := fs.String("user-dn", "", "DN of the user (required)")
	typ := fs.String("type", "vignette", "photo type: vignette or passeport")
	chemin := fs.String("chemin", "", "path of the photo file (required)")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if *userDN == "" {
		return &codeSortie{code: 2, err: errors.New("the --user-dn option is required")}
	}
	if *chemin == "" {
		return &codeSortie{code: 2, err: errors.New("the --chemin option is required")}
	}

	params := ad.PhotoParams{
		UserDN: *userDN,
		Type:   ad.PhotoType(*typ),
		Chemin: *chemin,
	}

	result := ad.PhotoResult{
		UserDN:   params.UserDN,
		Type:     params.Type,
		Chemin:   params.Chemin,
		Statut:   "attente_ad",
		Detaille: "AD connection required to check that the account exists",
	}

	if *jsonOut {
		return ecrireJSON(stdout, result)
	}
	fmt.Fprintf(stdout, "User        : %s\n", result.UserDN)
	fmt.Fprintf(stdout, "Type        : %s\n", result.Type)
	fmt.Fprintf(stdout, "Path        : %s\n", result.Chemin)
	fmt.Fprintf(stdout, "Status      : %s\n", result.Statut)
	fmt.Fprintf(stdout, "Detail      : %s\n", result.Detaille)
	return nil
}

// cmdPhotosExecute applies a photo (writes thumbnailPhoto/jpegPhoto to the AD).
func cmdPhotosExecute(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("photos execute", flag.ContinueOnError)
	userDN := fs.String("user-dn", "", "DN of the user (required)")
	typ := fs.String("type", "vignette", "photo type: vignette or passeport")
	chemin := fs.String("chemin", "", "path of the photo file (required)")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if *userDN == "" {
		return &codeSortie{code: 2, err: errors.New("the --user-dn option is required")}
	}
	if *chemin == "" {
		return &codeSortie{code: 2, err: errors.New("the --chemin option is required")}
	}

	params := ad.PhotoParams{
		UserDN: *userDN,
		Type:   ad.PhotoType(*typ),
		Chemin: *chemin,
	}

	result := ad.PhotoResult{
		UserDN:   params.UserDN,
		Type:     params.Type,
		Chemin:   params.Chemin,
		Statut:   "attente_ad",
		Detaille: "AD connection required to apply the photo",
	}

	if *jsonOut {
		return ecrireJSON(stdout, result)
	}
	fmt.Fprintf(stdout, "User        : %s\n", result.UserDN)
	fmt.Fprintf(stdout, "Type        : %s\n", result.Type)
	fmt.Fprintf(stdout, "Path        : %s\n", result.Chemin)
	fmt.Fprintf(stdout, "Status      : %s\n", result.Statut)
	fmt.Fprintf(stdout, "Detail      : %s\n", result.Detaille)
	return nil
}
