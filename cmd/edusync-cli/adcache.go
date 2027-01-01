package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/estemobs/EduSync-AD/internal/ad"
)

// cmdADCache handles the local SQLite AD cache (T2).
func cmdADCache(args []string, stdout, _ io.Writer) error {
	if len(args) == 0 {
		return &codeSortie{code: 2, err: errors.New("missing subcommand: stats, ous, groups, users, search or sync")}
	}
	switch args[0] {
	case "stats":
		return cmdADCacheStats(args[1:], stdout)
	case "ous":
		return cmdADCacheOUs(args[1:], stdout)
	case "groups":
		return cmdADCacheGroups(args[1:], stdout)
	case "users":
		return cmdADCacheUsers(args[1:], stdout)
	case "search":
		return cmdADCacheSearch(args[1:], stdout)
	case "sync":
		return cmdADCacheSync(args[1:], stdout)
	default:
		return &codeSortie{code: 2, err: fmt.Errorf("unknown subcommand %q", args[0])}
	}
}

// ouvrirCacheAD opens the cache (empty path = default path).
func ouvrirCacheAD(chemin string) (*ad.ADCache, error) {
	if chemin == "" {
		defaut, err := ad.CheminCacheParDefaut()
		if err != nil {
			return nil, err
		}
		chemin = defaut
	}
	return ad.NewADCache(chemin, 0)
}

func cmdADCacheStats(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("ad-cache stats", flag.ContinueOnError)
	chemin := fs.String("cache", "", "path of the cache file (default: user profile)")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}

	cache, err := ouvrirCacheAD(*chemin)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	defer func() { _ = cache.Close() }()

	stats := cache.Stats()
	if *jsonOut {
		return ecrireJSON(stdout, stats)
	}
	fmt.Fprintf(stdout, "Path           : %s\n", cache.Chemin())
	fmt.Fprintf(stdout, "OUs                : %d\n", stats.OUsCount)
	fmt.Fprintf(stdout, "Groups         : %d\n", stats.GroupsCount)
	fmt.Fprintf(stdout, "Users          : %d\n", stats.UsersCount)
	fmt.Fprintf(stdout, "Last sync      : %s\n", formaterHorodatage(stats.LastSync))
	fmt.Fprintf(stdout, "Last uSNChanged: %d\n", stats.LastUSNChanged)
	fmt.Fprintf(stdout, "Outdated       : %v\n", cache.IsStale())
	return nil
}

func cmdADCacheOUs(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("ad-cache ous", flag.ContinueOnError)
	chemin := fs.String("cache", "", "path of the cache file")
	parent := fs.String("parent", "", "DN of the parent OU (empty = all)")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}

	cache, err := ouvrirCacheAD(*chemin)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	defer func() { _ = cache.Close() }()

	ous, err := cache.GetOUs(*parent)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	if *jsonOut {
		return ecrireJSON(stdout, ous)
	}
	for _, o := range ous {
		fmt.Fprintf(stdout, "%s\n", o.DN)
	}
	return nil
}

func cmdADCacheGroups(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("ad-cache groups", flag.ContinueOnError)
	chemin := fs.String("cache", "", "path of the cache file")
	ou := fs.String("ou", "", "DN of the OU (empty = all)")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}

	cache, err := ouvrirCacheAD(*chemin)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	defer func() { _ = cache.Close() }()

	groupes, err := cache.GetGroups(*ou)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	if *jsonOut {
		return ecrireJSON(stdout, groupes)
	}
	for _, g := range groupes {
		fmt.Fprintf(stdout, "%s (%d membre(s))\n", g.DN, g.MemberCount)
	}
	return nil
}

func cmdADCacheUsers(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("ad-cache users", flag.ContinueOnError)
	chemin := fs.String("cache", "", "path of the cache file")
	ou := fs.String("ou", "", "DN of the OU (required)")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if *ou == "" {
		return &codeSortie{code: 2, err: errors.New("the --ou option is required")}
	}

	cache, err := ouvrirCacheAD(*chemin)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	defer func() { _ = cache.Close() }()

	users, err := cache.GetUsersInOU(*ou)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	if *jsonOut {
		return ecrireJSON(stdout, users)
	}
	for _, u := range users {
		etat := "actif"
		if u.Desactive {
			etat = "disabled"
		}
		fmt.Fprintf(stdout, "%s (%s, %s)\n", u.SAM, u.CN, etat)
	}
	return nil
}

func cmdADCacheSearch(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("ad-cache search", flag.ContinueOnError)
	chemin := fs.String("cache", "", "path of the cache file")
	query := fs.String("query", "", "text to search for (SAM or CN)")
	limit := fs.Int("limit", 100, "maximum number of results")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}
	if *query == "" {
		return &codeSortie{code: 2, err: errors.New("the --query option is required")}
	}

	cache, err := ouvrirCacheAD(*chemin)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	defer func() { _ = cache.Close() }()

	users, err := cache.SearchUsers(*query, *limit)
	if err != nil {
		return &codeSortie{code: 1, err: err}
	}
	if *jsonOut {
		return ecrireJSON(stdout, users)
	}
	for _, u := range users {
		fmt.Fprintf(stdout, "%s (%s)\n", u.SAM, u.CN)
	}
	return nil
}

func cmdADCacheSync(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("ad-cache sync", flag.ContinueOnError)
	chemin := fs.String("cache", "", "path of the cache file")
	full := fs.Bool("full", false, "full synchronization")
	jsonOut := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return &codeSortie{code: 2, err: err}
	}

	mode := "incremental"
	if *full {
		mode = "complet"
	}
	type resultat struct {
		Chemin   string
		Mode     string
		Statut   string
		Detaille string
	}
	result := resultat{
		Chemin:   *chemin,
		Mode:     mode,
		Statut:   "attente_ad",
		Detaille: "AD connection required to synchronize the cache",
	}
	if *jsonOut {
		return ecrireJSON(stdout, result)
	}
	fmt.Fprintf(stdout, "Status : %s\n", result.Statut)
	fmt.Fprintf(stdout, "Detail : %s\n", result.Detaille)
	return nil
}

// formaterHorodatage formats a Unix timestamp (seconds) for display.
func formaterHorodatage(secondes float64) string {
	if secondes <= 0 {
		return "never"
	}
	return time.Unix(int64(secondes), 0).Format("2006-01-02 15:04:05")
}
