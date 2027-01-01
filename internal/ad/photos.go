// Package ad handles the identity photos (M12 of the roadmap).
//
// Every operation follows the pattern: Validate() → Simulate() → Execute() → Audit()
// (ROADMAP_GO_MIGRATION.md §3). The simulation mode is the default path.
//
// The photos are stored in the LDAP attribute thumbnailPhoto (thumbnail
// shown by Windows Explorer) or jpegPhoto (passport-type photo used by the
// labels and the photo directory). Before writing, the image is cropped to
// 3:4, resized then encoded again as JPEG, and its size is limited to
// 200 KB.
package ad

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/gif" // registers the GIF decoder for image.Decode
	"image/jpeg"
	_ "image/png" // registers the PNG decoder for image.Decode
	"os"
	"path/filepath"

	"github.com/go-ldap/ldap/v3"
)

// PhotoType is the type of photo.
type PhotoType string

const (
	// PhotoTypeVignette is a small photo for the thumbnail/explorer.
	PhotoTypeVignette PhotoType = "vignette"
	// PhotoTypePasseport is a passport-type photo for the labels/photo directory.
	PhotoTypePasseport PhotoType = "passeport"
)

const (
	// TailleMaxPhoto is the maximum size accepted for a photo (200 KB).
	TailleMaxPhoto = 200 * 1024
	// qualiteJPEG is the JPEG encoding quality of the prepared photos.
	qualiteJPEG = 85
	// photoVignetteLargeur and photoVignetteHauteur are the size of the
	// thumbnail cropped to 3:4.
	photoVignetteLargeur = 96
	photoVignetteHauteur = 128
	// photoPasseportLargeur and photoPasseportHauteur are the size of the
	// passport photo cropped to 3:4.
	photoPasseportLargeur = 300
	photoPasseportHauteur = 400
)

// Valide checks that the photo type is known.
func (t PhotoType) Valide() bool {
	switch t {
	case PhotoTypeVignette, PhotoTypePasseport:
		return true
	}
	return false
}

// Sentinel errors for the photos.
// ErrUserDNManquant is defined in profiles.go (same package).
var (
	// ErrPhotoTypeInvalide is returned when the photo type is unknown.
	ErrPhotoTypeInvalide = errors.New("ad: type de photo invalide")
	// ErrCheminPhotoManquant is returned when the path is required but missing.
	ErrCheminPhotoManquant = errors.New("ad: chemin de photo obligatoire")
	// ErrPhotoTropGrosse is returned when the photo is over the maximum size.
	ErrPhotoTropGrosse = errors.New("ad: photo trop volumineuse (max 200 Ko)")
	// ErrPhotoIllisible is returned when the file is not a usable JPEG.
	ErrPhotoIllisible = errors.New("ad: photo illisible (JPEG attendu)")
)

// PhotoParams describes the parameters that set a photo.
type PhotoParams struct {
	UserDN string    // DN of the target user
	Type   PhotoType // type de photo (vignette, passeport)
	Chemin string    // path of the photo file on disk
	Taille int64     // known size of the file (0 = unknown, read again from disk)
}

// Validate checks that the parameters are consistent.
func (p *PhotoParams) Validate() error {
	if p.UserDN == "" {
		return ErrUserDNManquant
	}
	if !p.Type.Valide() {
		return ErrPhotoTypeInvalide
	}
	if p.Chemin == "" {
		return ErrCheminPhotoManquant
	}
	if p.Taille > TailleMaxPhoto {
		return ErrPhotoTropGrosse
	}
	return nil
}

// PhotoResult describes the result of a photo operation.
type PhotoResult struct {
	UserDN   string    // DN of the user
	Type     PhotoType // applied type
	Chemin   string    // path of the photo file
	Taille   int64     // taille en octets
	Statut   string    // "succes" | "echec" | "skip"
	Detaille string    // detail / error message
}

// attributPhoto returns the target LDAP attribute for the photo type.
func attributPhoto(t PhotoType) string {
	if t == PhotoTypePasseport {
		return "jpegPhoto"
	}
	return "thumbnailPhoto"
}

// dimensionsCible returns the 3:4 crop dimensions for a given type.
func dimensionsCible(t PhotoType) (largeur, hauteur int) {
	if t == PhotoTypePasseport {
		return photoPasseportLargeur, photoPasseportHauteur
	}
	return photoVignetteLargeur, photoVignetteHauteur
}

// lireFichierPhoto reads a whole photo file from disk.
func lireFichierPhoto(chemin string) ([]byte, error) {
	donnees, err := os.ReadFile(chemin)
	if err != nil {
		return nil, fmt.Errorf("ad: lecture de %s: %w", chemin, err)
	}
	return donnees, nil
}

// tailleFichier returns the size in bytes of a photo file.
func tailleFichier(chemin string) (int64, error) {
	info, err := os.Stat(chemin)
	if err != nil {
		return 0, fmt.Errorf("ad: stat de %s: %w", chemin, err)
	}
	return info.Size(), nil
}

// preparerPhotoFichier reads, validates (size + format) then prepares the
// photo before it is written to the directory. It returns the bytes encoded
// as JPEG and their final size.
func preparerPhotoFichier(params PhotoParams) ([]byte, int64, error) {
	donnees, err := lireFichierPhoto(params.Chemin)
	if err != nil {
		return nil, 0, err
	}
	if len(donnees) > TailleMaxPhoto {
		return nil, int64(len(donnees)), ErrPhotoTropGrosse
	}

	largeur, hauteur := dimensionsCible(params.Type)
	prete, err := preparerImageJPEG(donnees, largeur, hauteur)
	if err != nil {
		return nil, int64(len(donnees)), err
	}
	return prete, int64(len(prete)), nil
}

// preparerImageJPEG decodes a JPEG image, crops it to the target
// width:height ratio (centred), resizes it then encodes it again as JPEG.
func preparerImageJPEG(donnees []byte, largeur, hauteur int) ([]byte, error) {
	source, err := jpeg.Decode(bytes.NewReader(donnees))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrPhotoIllisible, err)
	}

	recadree := recadrerRatio(source, largeur, hauteur)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, recadree, &jpeg.Options{Quality: qualiteJPEG}); err != nil {
		return nil, fmt.Errorf("ad: encodage JPEG: %w", err)
	}
	return buf.Bytes(), nil
}

// PreparerPhotoJPEG reads a photo file (JPEG, PNG or GIF), crops it to the
// 3:4 ratio of the requested type and returns the normalised JPEG bytes and
// their dimensions. Used for the cloud profile photo (M19): the photo
// uploaded to Entra ID gets the same treatment as the one written to the AD.
func PreparerPhotoJPEG(chemin string, t PhotoType) ([]byte, int, int, error) {
	donnees, err := os.ReadFile(chemin)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("ad: lecture de %s: %w", chemin, err)
	}
	source, _, err := image.Decode(bytes.NewReader(donnees))
	if err != nil {
		return nil, 0, 0, fmt.Errorf("%w: %v", ErrPhotoIllisible, err)
	}
	largeur, hauteur := dimensionsCible(t)
	recadree := recadrerRatio(source, largeur, hauteur)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, recadree, &jpeg.Options{Quality: qualiteJPEG}); err != nil {
		return nil, 0, 0, fmt.Errorf("ad: encodage JPEG: %w", err)
	}
	return buf.Bytes(), largeur, hauteur, nil
}

// recadrerRatio crops the source image to the target ratio (centred) then
// samples it to the requested dimensions. The sampling uses the nearest
// source pixel, which is enough for a thumbnail and avoids any external
// dependency.
func recadrerRatio(source image.Image, largeur, hauteur int) *image.RGBA {
	b := source.Bounds()
	largeurSource, hauteurSource := float64(b.Dx()), float64(b.Dy())

	cadreLargeur, cadreHauteur := largeurSource, hauteurSource
	if largeurSource/hauteurSource > float64(largeur)/float64(hauteur) {
		// Image too wide: cut the sides.
		cadreLargeur = hauteurSource * float64(largeur) / float64(hauteur)
	} else {
		// Image too tall: cut the top and the bottom.
		cadreHauteur = largeurSource * float64(hauteur) / float64(largeur)
	}
	offsetX := (largeurSource - cadreLargeur) / 2
	offsetY := (hauteurSource - cadreHauteur) / 2

	dest := image.NewRGBA(image.Rect(0, 0, largeur, hauteur))
	for y := 0; y < hauteur; y++ {
		sy := int(offsetY + (float64(y)+0.5)*cadreHauteur/float64(hauteur))
		sy = borner(sy, 0, b.Dy()-1)
		for x := 0; x < largeur; x++ {
			sx := int(offsetX + (float64(x)+0.5)*cadreLargeur/float64(largeur))
			sx = borner(sx, 0, b.Dx()-1)
			dest.Set(x, y, source.At(b.Min.X+sx, b.Min.Y+sy))
		}
	}
	return dest
}

// borner keeps a value within [min, max].
func borner(valeur, min, max int) int {
	if valeur < min {
		return min
	}
	if valeur > max {
		return max
	}
	return valeur
}

// PhotoSimulate simulates the change of a photo (checks that the account
// and the file exist, without changing the directory).
func (p *Pool) PhotoSimulate(ctx context.Context, params PhotoParams) (*PhotoResult, error) {
	if err := params.Validate(); err != nil {
		return nil, err
	}

	u, err := p.UserGet(ctx, params.UserDN)
	if err != nil {
		return &PhotoResult{
			UserDN:   params.UserDN,
			Type:     params.Type,
			Chemin:   params.Chemin,
			Statut:   "echec",
			Detaille: fmt.Sprintf("utilisateur introuvable: %v", err),
		}, nil
	}

	taille, err := tailleFichier(params.Chemin)
	if err != nil {
		return &PhotoResult{
			UserDN:   u.DN,
			Type:     params.Type,
			Chemin:   params.Chemin,
			Statut:   "echec",
			Detaille: fmt.Sprintf("fichier introuvable: %v", err),
		}, nil
	}
	if taille > TailleMaxPhoto {
		return &PhotoResult{
			UserDN:   u.DN,
			Type:     params.Type,
			Chemin:   params.Chemin,
			Taille:   taille,
			Statut:   "echec",
			Detaille: ErrPhotoTropGrosse.Error(),
		}, nil
	}

	return &PhotoResult{
		UserDN:   u.DN,
		Type:     params.Type,
		Chemin:   params.Chemin,
		Taille:   taille,
		Statut:   "succes",
		Detaille: fmt.Sprintf("photo %s à appliquer pour %s (%s)", params.Type, u.SAMAccountName, FormateTaille(taille)),
	}, nil
}

// PhotoExecute really applies the photo (writes thumbnailPhoto or
// jpegPhoto after the 3:4 crop and the JPEG encoding).
func (p *Pool) PhotoExecute(ctx context.Context, params PhotoParams) (*PhotoResult, error) {
	if err := params.Validate(); err != nil {
		return nil, err
	}

	sim, err := p.PhotoSimulate(ctx, params)
	if err != nil {
		return nil, err
	}
	if sim.Statut == "echec" {
		return sim, fmt.Errorf("simulation échouée: %s", sim.Detaille)
	}

	// Image preparation (3:4 crop, resizing, encoding).
	donnees, taille, err := preparerPhotoFichier(params)
	if err != nil {
		return &PhotoResult{
			UserDN:   sim.UserDN,
			Type:     params.Type,
			Chemin:   params.Chemin,
			Taille:   taille,
			Statut:   "echec",
			Detaille: err.Error(),
		}, nil
	}

	conn, err := p.Get(ctx)
	if err != nil {
		return nil, err
	}
	defer p.Put(conn)

	attribut := attributPhoto(params.Type)
	modReq := ldap.NewModifyRequest(params.UserDN, nil)
	// The photo attributes are binary: the value is sent as is with the
	// ASN.1 OCTET STRING tag (go-ldap encodes []string as bytes).
	modReq.Replace(attribut, []string{string(donnees)})
	if err := conn.Modify(modReq); err != nil {
		return &PhotoResult{
			UserDN:   sim.UserDN,
			Type:     params.Type,
			Chemin:   params.Chemin,
			Taille:   taille,
			Statut:   "echec",
			Detaille: fmt.Sprintf("écriture %s: %v", attribut, err),
		}, nil
	}

	return &PhotoResult{
		UserDN:   sim.UserDN,
		Type:     params.Type,
		Chemin:   params.Chemin,
		Taille:   taille,
		Statut:   "succes",
		Detaille: fmt.Sprintf("photo %s appliquée pour %s (%s)", params.Type, sim.UserDN, FormateTaille(taille)),
	}, nil
}

// PhotoBulkParams describes a bulk photo operation.
type PhotoBulkParams struct {
	UserDNs []string  // DNs of the users (empty = everyone in the OU)
	OU      string    // OU used to select all its users
	Type    PhotoType // type de photo
	Dossier string    // folder with the photos (named <sAMAccountName>.jpg)
}

// Validate checks the bulk parameters.
func (p *PhotoBulkParams) Validate() error {
	if len(p.UserDNs) == 0 && p.OU == "" {
		return errors.New("ad: au moins un user DN ou une OU est obligatoire")
	}
	if !p.Type.Valide() {
		return ErrPhotoTypeInvalide
	}
	if p.Dossier == "" {
		return errors.New("ad: dossier de photos obligatoire")
	}
	return nil
}

// PhotoBulkExecute applies the photo to several users. The file is
// searched in Dossier under the name <sAMAccountName>.jpg.
func (p *Pool) PhotoBulkExecute(ctx context.Context, params PhotoBulkParams) ([]PhotoResult, error) {
	if err := params.Validate(); err != nil {
		return nil, err
	}

	var users []*User
	var err error

	if len(params.UserDNs) > 0 {
		for _, dn := range params.UserDNs {
			u, e := p.UserGet(ctx, dn)
			if e == nil {
				users = append(users, u)
			}
		}
	} else {
		users, err = p.UserSearch(ctx, params.OU,
			"(&(objectClass=user)(objectCategory=person))",
			[]string{"dn", "sAMAccountName", "displayName"}, 0)
		if err != nil {
			return nil, fmt.Errorf("recherche utilisateurs dans %s: %w", params.OU, err)
		}
	}

	results := make([]PhotoResult, 0, len(users))
	for _, u := range users {
		chemin := filepath.Join(params.Dossier, u.SAMAccountName+".jpg")
		userParams := PhotoParams{
			UserDN: u.DN,
			Type:   params.Type,
			Chemin: chemin,
		}
		result, err := p.PhotoExecute(ctx, userParams)
		if err != nil {
			result = &PhotoResult{
				UserDN:   u.DN,
				Type:     params.Type,
				Chemin:   chemin,
				Statut:   "echec",
				Detaille: err.Error(),
			}
		}
		results = append(results, *result)
	}

	return results, nil
}
