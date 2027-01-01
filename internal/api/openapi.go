package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// NomFichierOpenAPI is the OpenAPI document written to disk (root of the
// working folder, like `api-spec.json` on the Python side).
const NomFichierOpenAPI = "api-spec.json"

// TitreDocument is the title of the OpenAPI document.
const TitreDocument = "EduSync AD REST API"

// DescriptionDocument describes the API in the OpenAPI document.
const DescriptionDocument = "REST API to manage the life cycle of " +
	"Active Directory accounts — schools, small businesses, local authorities. " +
	"Standard architecture (http.server on the Python side, net/http on the Go side): " +
	"no external dependency."

// openapi builds the OpenAPI 3.0.3 document (route `GET /openapi.json`).
func (d Dependances) openapi(_ *Requete) (int, any) {
	return ReponseOK(DocumentOpenAPI(d.Version, d.Routeur))
}

// DocumentOpenAPI generates the OpenAPI 3.0.3 document from the registered
// routes.
//
// The paths are described without their `/api/v1` prefix (the standard
// OpenAPI server), and the path parameters are derived from the patterns.
func DocumentOpenAPI(version string, routeur *Routeur) map[string]any {
	if version == "" {
		version = VersionAPI
	}
	chemins := map[string]any{}
	if routeur != nil {
		for _, route := range routeur.Routes() {
			if route.Publique {
				continue // the documentation does not document itself
			}
			chemin := strings.TrimPrefix(route.Motif, PrefixeAPI)
			if chemin == "" || !strings.HasPrefix(chemin, "/") {
				continue
			}
			operations, ok := chemins[chemin].(map[string]any)
			if !ok {
				operations = map[string]any{}
				chemins[chemin] = operations
			}
			operations[strings.ToLower(route.Methode)] = operationOpenAPI(route)
		}
	}

	return map[string]any{
		"openapi": "3.0.3",
		"info": map[string]any{
			"title":       TitreDocument,
			"description": DescriptionDocument,
			"version":     version,
			"license":     map[string]any{"name": "MIT"},
		},
		"servers": []map[string]any{
			{"url": PrefixeAPI, "description": "Local API"},
		},
		"tags": []map[string]any{
			{"name": "users", "description": "Account management"},
			{"name": "groups", "description": "Group management"},
			{"name": "ous", "description": "Organizational units"},
			{"name": "portal", "description": "Self-service portal"},
			{"name": "webhooks", "description": "Event notifications"},
			{"name": "audit", "description": "Action log"},
			{"name": "meta", "description": "Health and information"},
		},
		"components": map[string]any{
			"securitySchemes": map[string]any{
				"ApiKeyHeader": map[string]any{
					"type": "apiKey",
					"in":   "header",
					"name": "X-API-Key",
				},
				"BearerAuth": map[string]any{
					"type":         "http",
					"scheme":       "bearer",
					"bearerFormat": "api-key",
				},
			},
			"schemas": schemasOpenAPI(),
		},
		"security": []map[string]any{
			{"ApiKeyHeader": []string{}},
			{"BearerAuth": []string{}},
		},
		"paths": chemins,
	}
}

// operationOpenAPI describes an operation from a route.
func operationOpenAPI(route Route) map[string]any {
	operation := map[string]any{
		"operationId": operationID(route),
		"summary":     resumeRoute(route),
		"tags":        []string{etiquetteRoute(route.Motif)},
		"responses": map[string]any{
			"200": map[string]any{"description": "Success"},
			"401": map[string]any{"description": "Missing or invalid API key"},
			"403": map[string]any{"description": "Insufficient permissions"},
		},
	}
	if parametres := parametresRoute(route.Motif); len(parametres) > 0 {
		operation["parameters"] = parametres
	}
	switch route.Methode {
	case http.MethodPost, http.MethodPatch:
		operation["requestBody"] = map[string]any{
			"required": false,
			"content": map[string]any{
				"application/json": map[string]any{"schema": map[string]any{"type": "object"}},
			},
		}
		operation["responses"].(map[string]any)["422"] =
			map[string]any{"description": "Invalid data"}
	}
	return operation
}

// operationID builds a readable and stable identifier for the operation.
func operationID(route Route) string {
	chemin := strings.TrimPrefix(route.Motif, PrefixeAPI)
	remplacement := strings.NewReplacer("/", "_", "{", "", "}", "")
	return strings.ToLower(route.Methode) + remplacement.Replace(chemin)
}

// resumeRoute returns a short label for the route.
func resumeRoute(route Route) string {
	chemin := strings.TrimPrefix(route.Motif, PrefixeAPI)
	libelles := map[string]string{
		"GET /users":                 "List users",
		"POST /users":                "Create a user",
		"GET /users/{sam}":           "User details",
		"PATCH /users/{sam}":         "Edit a user",
		"DELETE /users/{sam}":        "Delete a user",
		"POST /users/{sam}/password": "Reset a password",
		"GET /groups":                "List groups",
		"POST /groups":               "Create a group",
		"GET /groups/{cn}":           "Group details",
		"GET /ous":                   "List organizational units",
		"POST /ous":                  "Create an organizational unit",
		"GET /ous/{dn}":              "Organizational unit details",
		"GET /portal/requests":       "List pre-registration requests",
		"POST /portal/requests/{demande_id}/approve": "Approve a request",
		"POST /portal/requests/{demande_id}/refuse":  "Refuse a request",
		"GET /webhooks":                    "List webhooks",
		"POST /webhooks":                   "Create a webhook",
		"GET /webhooks/{webhook_id}":       "Webhook details",
		"PATCH /webhooks/{webhook_id}":     "Edit a webhook",
		"DELETE /webhooks/{webhook_id}":    "Delete a webhook",
		"POST /webhooks/{webhook_id}/test": "Send a test event",
		"GET /webhooks/events":             "List the available events",
		"GET /audit":                       "View the action log",
		"GET /health":                      "Service status",
		"GET /info":                        "Information and entry points",
	}
	if libelle, ok := libelles[route.Methode+" "+chemin]; ok {
		return libelle
	}
	return route.Methode + " " + chemin
}

// etiquetteRoute ties a path to its OpenAPI tag.
func etiquetteRoute(motif string) string {
	chemin := strings.TrimPrefix(motif, PrefixeAPI)
	premier := strings.SplitN(strings.TrimPrefix(chemin, "/"), "/", 2)[0]
	switch premier {
	case "users", "groups", "ous", "portal", "webhooks", "audit":
		return premier
	default:
		return "meta"
	}
}

// parametresRoute derives the path parameters of a pattern (`{sam}`).
func parametresRoute(motif string) []map[string]any {
	var parametres []map[string]any
	for _, trouve := range motifParam.FindAllStringSubmatch(motif, -1) {
		parametres = append(parametres, map[string]any{
			"name":     trouve[1],
			"in":       "path",
			"required": true,
			"schema":   map[string]any{"type": "string"},
		})
	}
	return parametres
}

// schemasOpenAPI describes the objects handled.
func schemasOpenAPI() map[string]any {
	return map[string]any{
		"Utilisateur": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"sam":   map[string]any{"type": "string", "example": "l.martin"},
				"cn":    map[string]any{"type": "string", "example": "Léa Martin"},
				"mail":  map[string]any{"type": "string", "format": "email"},
				"dn":    map[string]any{"type": "string"},
				"upn":   map[string]any{"type": "string"},
				"ou":    map[string]any{"type": "string"},
				"actif": map[string]any{"type": "boolean"},
			},
		},
		"Groupe": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"cn":          map[string]any{"type": "string"},
				"sam":         map[string]any{"type": "string"},
				"description": map[string]any{"type": "string"},
				"dn":          map[string]any{"type": "string"},
				"members": map[string]any{
					"type":  "array",
					"items": map[string]any{"type": "string"},
				},
			},
		},
		"Unite": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"dn":          map[string]any{"type": "string"},
				"name":        map[string]any{"type": "string"},
				"description": map[string]any{"type": "string"},
			},
		},
		"Demande": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id":         map[string]any{"type": "string"},
				"profil":     map[string]any{"type": "string"},
				"prenom":     map[string]any{"type": "string"},
				"nom":        map[string]any{"type": "string"},
				"mail":       map[string]any{"type": "string", "format": "email"},
				"classe":     map[string]any{"type": "string"},
				"motif":      map[string]any{"type": "string"},
				"statut":     map[string]any{"type": "string"},
				"created_at": map[string]any{"type": "string", "format": "date-time"},
			},
		},
		"Webhook": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id":     map[string]any{"type": "string"},
				"name":   map[string]any{"type": "string"},
				"url":    map[string]any{"type": "string", "format": "uri"},
				"events": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"active": map[string]any{"type": "boolean"},
				"retry_policy": map[string]any{
					"type": "string",
					"enum": []string{"exponential", "fixed", "none"},
				},
				"max_retries":     map[string]any{"type": "integer", "minimum": 0, "maximum": 20},
				"timeout_seconds": map[string]any{"type": "number", "minimum": 1, "maximum": 60},
			},
		},
		"Reponse": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"success": map[string]any{"type": "boolean"},
				"data":    map[string]any{},
				"meta":    map[string]any{"type": "object"},
			},
		},
		"Error": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"success": map[string]any{"type": "boolean", "example": false},
				"error": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"code":    map[string]any{"type": "string"},
						"message": map[string]any{"type": "string"},
						"details": map[string]any{"type": "object"},
					},
				},
			},
		},
	}
}

// EcrireDocumentOpenAPI writes the document to disk (`api-spec.json`).
func EcrireDocumentOpenAPI(chemin, version string, routeur *Routeur) (string, error) {
	if chemin == "" {
		chemin = NomFichierOpenAPI
	}
	if err := os.MkdirAll(filepath.Dir(chemin), 0o700); err != nil {
		return "", err
	}
	donnees, err := json.MarshalIndent(DocumentOpenAPI(version, routeur), "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(chemin, donnees, 0o600); err != nil {
		return "", err
	}
	return chemin, nil
}
