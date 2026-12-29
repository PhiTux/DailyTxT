package handlers

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"strconv"
	"strings"

	"github.com/phitux/dailytxt/backend/utils"
)

// LogRequest represents the log request body
type LogRequest struct {
	Day         int    `json:"day"`
	Month       int    `json:"month"`
	Year        int    `json:"year"`
	Text        string `json:"text"`
	DateWritten string `json:"date_written"`
}

type AddPinRequest struct {
	Lat   float64 `json:"lat"`
	Lon   float64 `json:"lon"`
	Text  string  `json:"text"`
	Day   int     `json:"day"`
	Month int     `json:"month"`
	Year  int     `json:"year"`
}

// AddPin saves a pin for a specific day.
// Stored encrypted: lat, lon, text. Stored plain: id.
func AddPin(w http.ResponseWriter, r *http.Request) {
	userID, ok := r.Context().Value(utils.UserIDKey).(int)
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	derivedKey, ok := r.Context().Value(utils.DerivedKeyKey).(string)
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	var req AddPinRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	day := req.Day
	month := req.Month
	year := req.Year

	if day <= 0 || month <= 0 || year <= 0 {
		http.Error(w, "Missing or invalid date", http.StatusBadRequest)
		return
	}

	userLock := utils.UserDataLock(userID)
	userLock.Lock()
	defer userLock.Unlock()

	content, err := utils.GetMonth(userID, year, month)
	if err != nil {
		http.Error(w, fmt.Sprintf("Error retrieving month data: %v", err), http.StatusInternalServerError)
		return
	}

	encKey, err := utils.GetEncryptionKey(userID, derivedKey)
	if err != nil {
		http.Error(w, fmt.Sprintf("Error getting encryption key: %v", err), http.StatusInternalServerError)
		return
	}

	latStr := strconv.FormatFloat(req.Lat, 'f', -1, 64)
	lonStr := strconv.FormatFloat(req.Lon, 'f', -1, 64)
	encLat, err := utils.EncryptText(latStr, encKey)
	if err != nil {
		http.Error(w, fmt.Sprintf("Error encrypting latitude: %v", err), http.StatusInternalServerError)
		return
	}
	encLon, err := utils.EncryptText(lonStr, encKey)
	if err != nil {
		http.Error(w, fmt.Sprintf("Error encrypting longitude: %v", err), http.StatusInternalServerError)
		return
	}
	encText, err := utils.EncryptText(req.Text, encKey)
	if err != nil {
		http.Error(w, fmt.Sprintf("Error encrypting pin text: %v", err), http.StatusInternalServerError)
		return
	}

	days, ok := content["days"].([]any)
	if !ok {
		days = []any{}
	}

	dayIndex := -1
	for i, dayInterface := range days {
		dayObj, ok := dayInterface.(map[string]any)
		if !ok {
			continue
		}
		dayNum, ok := dayObj["day"].(float64)
		if ok && int(dayNum) == day {
			dayIndex = i
			break
		}
	}

	if dayIndex == -1 {
		days = append(days, map[string]any{"day": day})
		dayIndex = len(days) - 1
	}

	dayObj, ok := days[dayIndex].(map[string]any)
	if !ok {
		http.Error(w, "Invalid day object", http.StatusInternalServerError)
		return
	}

	pinsAny, ok := dayObj["pins"].([]any)
	if !ok {
		pinsAny = []any{}
	}

	maxID := 0
	for _, pinInterface := range pinsAny {
		pinObj, ok := pinInterface.(map[string]any)
		if !ok {
			continue
		}

		switch idVal := pinObj["id"].(type) {
		case float64:
			if int(idVal) > maxID {
				maxID = int(idVal)
			}
		case int:
			if idVal > maxID {
				maxID = idVal
			}
		case string:
			if parsed, err := strconv.Atoi(idVal); err == nil && parsed > maxID {
				maxID = parsed
			}
		}
	}

	newID := maxID + 1
	pinsAny = append(pinsAny, map[string]any{
		"id":   newID,
		"lat":  encLat,
		"lon":  encLon,
		"text": encText,
	})

	dayObj["pins"] = pinsAny
	days[dayIndex] = dayObj
	content["days"] = days

	if err := utils.WriteMonth(userID, year, month, content); err != nil {
		http.Error(w, fmt.Sprintf("Error writing month data: %v", err), http.StatusInternalServerError)
		return
	}

	utils.JSONResponse(w, http.StatusOK, map[string]any{
		"success": true,
		"pin": map[string]any{
			"id":   newID,
			"lat":  req.Lat,
			"lon":  req.Lon,
			"text": req.Text,
		},
	})
}

type UpdatePinTextRequest struct {
	PinID int    `json:"pinId"`
	Text  string `json:"text"`
	Day   int    `json:"day"`
	Month int    `json:"month"`
	Year  int    `json:"year"`
}

// UpdatePinText updates the text of an existing pin.
func UpdatePinText(w http.ResponseWriter, r *http.Request) {
	userID, ok := r.Context().Value(utils.UserIDKey).(int)
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	derivedKey, ok := r.Context().Value(utils.DerivedKeyKey).(string)
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	var req UpdatePinTextRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	if req.PinID <= 0 || req.Day <= 0 || req.Month <= 0 || req.Year <= 0 {
		http.Error(w, "Missing or invalid pin/date data", http.StatusBadRequest)
		return
	}

	userLock := utils.UserDataLock(userID)
	userLock.Lock()
	defer userLock.Unlock()

	content, err := utils.GetMonth(userID, req.Year, req.Month)
	if err != nil {
		http.Error(w, fmt.Sprintf("Error retrieving month data: %v", err), http.StatusInternalServerError)
		return
	}

	encKey, err := utils.GetEncryptionKey(userID, derivedKey)
	if err != nil {
		http.Error(w, fmt.Sprintf("Error getting encryption key: %v", err), http.StatusInternalServerError)
		return
	}

	encText, err := utils.EncryptText(req.Text, encKey)
	if err != nil {
		http.Error(w, fmt.Sprintf("Error encrypting pin text: %v", err), http.StatusInternalServerError)
		return
	}

	days, ok := content["days"].([]any)
	if !ok {
		http.Error(w, "Day not found", http.StatusNotFound)
		return
	}

	dayIndex := -1
	for i, dayInterface := range days {
		dayObj, ok := dayInterface.(map[string]any)
		if !ok {
			continue
		}
		dayNum, ok := dayObj["day"].(float64)
		if ok && int(dayNum) == req.Day {
			dayIndex = i
			break
		}
	}

	if dayIndex == -1 {
		http.Error(w, "Day not found", http.StatusNotFound)
		return
	}

	dayObj, ok := days[dayIndex].(map[string]any)
	if !ok {
		http.Error(w, "Invalid day object", http.StatusInternalServerError)
		return
	}

	pinsAny, ok := dayObj["pins"].([]any)
	if !ok {
		http.Error(w, "Pin not found", http.StatusNotFound)
		return
	}

	pinUpdated := false
	for i, pinInterface := range pinsAny {
		pinObj, ok := pinInterface.(map[string]any)
		if !ok {
			continue
		}

		id := 0
		switch idVal := pinObj["id"].(type) {
		case float64:
			id = int(idVal)
		case int:
			id = idVal
		case string:
			parsed, err := strconv.Atoi(idVal)
			if err != nil {
				continue
			}
			id = parsed
		default:
			continue
		}

		if id == req.PinID {
			pinObj["text"] = encText
			pinsAny[i] = pinObj
			pinUpdated = true
			break
		}
	}

	if !pinUpdated {
		http.Error(w, "Pin not found", http.StatusNotFound)
		return
	}

	dayObj["pins"] = pinsAny
	days[dayIndex] = dayObj
	content["days"] = days

	if err := utils.WriteMonth(userID, req.Year, req.Month, content); err != nil {
		http.Error(w, fmt.Sprintf("Error writing month data: %v", err), http.StatusInternalServerError)
		return
	}

	utils.JSONResponse(w, http.StatusOK, map[string]any{
		"success": true,
	})
}

type DeletePinRequest struct {
	PinID int `json:"pinId"`
	Day   int `json:"day"`
	Month int `json:"month"`
	Year  int `json:"year"`
}

// DeletePin removes an existing pin from a specific day.
func DeletePin(w http.ResponseWriter, r *http.Request) {
	userID, ok := r.Context().Value(utils.UserIDKey).(int)
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	var req DeletePinRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	if req.PinID <= 0 || req.Day <= 0 || req.Month <= 0 || req.Year <= 0 {
		http.Error(w, "Missing or invalid pin/date data", http.StatusBadRequest)
		return
	}

	userLock := utils.UserDataLock(userID)
	userLock.Lock()
	defer userLock.Unlock()

	content, err := utils.GetMonth(userID, req.Year, req.Month)
	if err != nil {
		http.Error(w, fmt.Sprintf("Error retrieving month data: %v", err), http.StatusInternalServerError)
		return
	}

	days, ok := content["days"].([]any)
	if !ok {
		http.Error(w, "Day not found", http.StatusNotFound)
		return
	}

	dayIndex := -1
	for i, dayInterface := range days {
		dayObj, ok := dayInterface.(map[string]any)
		if !ok {
			continue
		}
		dayNum, ok := dayObj["day"].(float64)
		if ok && int(dayNum) == req.Day {
			dayIndex = i
			break
		}
	}

	if dayIndex == -1 {
		http.Error(w, "Day not found", http.StatusNotFound)
		return
	}

	dayObj, ok := days[dayIndex].(map[string]any)
	if !ok {
		http.Error(w, "Invalid day object", http.StatusInternalServerError)
		return
	}

	pinsAny, ok := dayObj["pins"].([]any)
	if !ok {
		http.Error(w, "Pin not found", http.StatusNotFound)
		return
	}

	filteredPins := make([]any, 0, len(pinsAny))
	pinDeleted := false
	for _, pinInterface := range pinsAny {
		pinObj, ok := pinInterface.(map[string]any)
		if !ok {
			filteredPins = append(filteredPins, pinInterface)
			continue
		}

		id := 0
		switch idVal := pinObj["id"].(type) {
		case float64:
			id = int(idVal)
		case int:
			id = idVal
		case string:
			parsed, err := strconv.Atoi(idVal)
			if err != nil {
				filteredPins = append(filteredPins, pinInterface)
				continue
			}
			id = parsed
		default:
			filteredPins = append(filteredPins, pinInterface)
			continue
		}

		if id == req.PinID {
			pinDeleted = true
			continue
		}

		filteredPins = append(filteredPins, pinObj)
	}

	if !pinDeleted {
		http.Error(w, "Pin not found", http.StatusNotFound)
		return
	}

	dayObj["pins"] = filteredPins
	days[dayIndex] = dayObj
	content["days"] = days

	if err := utils.WriteMonth(userID, req.Year, req.Month, content); err != nil {
		http.Error(w, fmt.Sprintf("Error writing month data: %v", err), http.StatusInternalServerError)
		return
	}

	utils.JSONResponse(w, http.StatusOK, map[string]any{
		"success": true,
	})
}

type MovePinRequest struct {
	PinID int     `json:"pinId"`
	Lat   float64 `json:"lat"`
	Lon   float64 `json:"lon"`
	Day   int     `json:"day"`
	Month int     `json:"month"`
	Year  int     `json:"year"`
}

// MovePin updates the position of an existing pin.
func MovePin(w http.ResponseWriter, r *http.Request) {
	userID, ok := r.Context().Value(utils.UserIDKey).(int)
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	derivedKey, ok := r.Context().Value(utils.DerivedKeyKey).(string)
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	var req MovePinRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	if req.PinID <= 0 || req.Day <= 0 || req.Month <= 0 || req.Year <= 0 {
		http.Error(w, "Missing or invalid pin/date data", http.StatusBadRequest)
		return
	}

	userLock := utils.UserDataLock(userID)
	userLock.Lock()
	defer userLock.Unlock()

	content, err := utils.GetMonth(userID, req.Year, req.Month)
	if err != nil {
		http.Error(w, fmt.Sprintf("Error retrieving month data: %v", err), http.StatusInternalServerError)
		return
	}

	encKey, err := utils.GetEncryptionKey(userID, derivedKey)
	if err != nil {
		http.Error(w, fmt.Sprintf("Error getting encryption key: %v", err), http.StatusInternalServerError)
		return
	}

	latStr := strconv.FormatFloat(req.Lat, 'f', -1, 64)
	lonStr := strconv.FormatFloat(req.Lon, 'f', -1, 64)
	encLat, err := utils.EncryptText(latStr, encKey)
	if err != nil {
		http.Error(w, fmt.Sprintf("Error encrypting latitude: %v", err), http.StatusInternalServerError)
		return
	}
	encLon, err := utils.EncryptText(lonStr, encKey)
	if err != nil {
		http.Error(w, fmt.Sprintf("Error encrypting longitude: %v", err), http.StatusInternalServerError)
		return
	}

	days, ok := content["days"].([]any)
	if !ok {
		http.Error(w, "Day not found", http.StatusNotFound)
		return
	}

	dayIndex := -1
	for i, dayInterface := range days {
		dayObj, ok := dayInterface.(map[string]any)
		if !ok {
			continue
		}
		dayNum, ok := dayObj["day"].(float64)
		if ok && int(dayNum) == req.Day {
			dayIndex = i
			break
		}
	}

	if dayIndex == -1 {
		http.Error(w, "Day not found", http.StatusNotFound)
		return
	}

	dayObj, ok := days[dayIndex].(map[string]any)
	if !ok {
		http.Error(w, "Invalid day object", http.StatusInternalServerError)
		return
	}

	pinsAny, ok := dayObj["pins"].([]any)
	if !ok {
		http.Error(w, "Pin not found", http.StatusNotFound)
		return
	}

	pinMoved := false
	for i, pinInterface := range pinsAny {
		pinObj, ok := pinInterface.(map[string]any)
		if !ok {
			continue
		}

		id := 0
		switch idVal := pinObj["id"].(type) {
		case float64:
			id = int(idVal)
		case int:
			id = idVal
		case string:
			parsed, err := strconv.Atoi(idVal)
			if err != nil {
				continue
			}
			id = parsed
		default:
			continue
		}

		if id == req.PinID {
			pinObj["lat"] = encLat
			pinObj["lon"] = encLon
			pinsAny[i] = pinObj
			pinMoved = true
			break
		}
	}

	if !pinMoved {
		http.Error(w, "Pin not found", http.StatusNotFound)
		return
	}

	dayObj["pins"] = pinsAny
	days[dayIndex] = dayObj
	content["days"] = days

	if err := utils.WriteMonth(userID, req.Year, req.Month, content); err != nil {
		http.Error(w, fmt.Sprintf("Error writing month data: %v", err), http.StatusInternalServerError)
		return
	}

	utils.JSONResponse(w, http.StatusOK, map[string]any{
		"success": true,
	})
}

// SaveLog handles saving a log entry
func SaveLog(w http.ResponseWriter, r *http.Request) {
	// Get user ID and derived key from context
	userID, ok := r.Context().Value(utils.UserIDKey).(int)
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	derivedKey, ok := r.Context().Value(utils.DerivedKeyKey).(string)
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	// Parse request body
	var req LogRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	userLock := utils.UserDataLock(userID)
	userLock.Lock()
	defer userLock.Unlock()

	// Get month data
	content, err := utils.GetMonth(userID, req.Year, req.Month)
	if err != nil {
		http.Error(w, fmt.Sprintf("Error retrieving month data: %v", err), http.StatusInternalServerError)
		return
	}

	// Check if there's a previous log to move to history
	historyAvailable := false
	days, ok := content["days"].([]any)
	if ok {
		for i, dayInterface := range days {
			day, ok := dayInterface.(map[string]any)
			if !ok {
				continue
			}

			dayNum, ok := day["day"].(float64)
			if !ok || int(dayNum) != req.Day {
				continue
			}

			// If this day has text, move it to history
			if text, ok := day["text"].(string); ok && text != "" {
				historyAvailable = true
				historyVersion := 0

				// Get or create history array
				var history []any
				if historyArray, ok := day["history"].([]any); ok {
					history = historyArray
					// Find highest version
					for _, historyItem := range history {
						if historyMap, ok := historyItem.(map[string]any); ok {
							if version, ok := historyMap["version"].(float64); ok && int(version) > historyVersion {
								historyVersion = int(version)
							}
						}
					}
				} else {
					history = []any{}
				}

				historyVersion++
				history = append(history, map[string]any{
					"version":      historyVersion,
					"text":         day["text"],
					"date_written": day["date_written"],
				})

				day["history"] = history
				days[i] = day
			}
			break
		}
		content["days"] = days
	}

	// Get encryption key
	encKey, err := utils.GetEncryptionKey(userID, derivedKey)
	if err != nil {
		http.Error(w, fmt.Sprintf("Error getting encryption key: %v", err), http.StatusInternalServerError)
		return
	}

	// Encrypt text and date_written
	encryptedText, err := utils.EncryptText(req.Text, encKey)
	if err != nil {
		http.Error(w, fmt.Sprintf("Error encrypting text: %v", err), http.StatusInternalServerError)
		return
	}

	encryptedDateWritten, err := utils.EncryptText(html.EscapeString(req.DateWritten), encKey)
	if err != nil {
		http.Error(w, fmt.Sprintf("Error encrypting date_written: %v", err), http.StatusInternalServerError)
		return
	}

	// Save new log
	found := false
	if days, ok := content["days"].([]any); ok {
		for i, dayInterface := range days {
			day, ok := dayInterface.(map[string]any)
			if !ok {
				continue
			}

			dayNum, ok := day["day"].(float64)
			if !ok || int(dayNum) != req.Day {
				continue
			}

			// Update existing day
			day["text"] = encryptedText
			day["date_written"] = encryptedDateWritten
			days[i] = day
			found = true
			break
		}

		if !found {
			// Add new day
			days = append(days, map[string]any{
				"day":          req.Day,
				"text":         encryptedText,
				"date_written": encryptedDateWritten,
			})
		}

		content["days"] = days
	} else {
		// Create new days array
		content["days"] = []any{
			map[string]any{
				"day":          req.Day,
				"text":         encryptedText,
				"date_written": encryptedDateWritten,
			},
		}
	}

	// Write month data
	if err := utils.WriteMonth(userID, req.Year, req.Month, content); err != nil {
		http.Error(w, fmt.Sprintf("Error writing month data: %v", err), http.StatusInternalServerError)
		return
	}

	// Return success
	utils.JSONResponse(w, http.StatusOK, map[string]any{
		"success":           true,
		"history_available": historyAvailable,
	})
}

// GetLog handles retrieving a log entry
func GetLog(w http.ResponseWriter, r *http.Request) {
	// Get user ID and derived key from context
	userID, ok := r.Context().Value(utils.UserIDKey).(int)
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	derivedKey, ok := r.Context().Value(utils.DerivedKeyKey).(string)
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	// Get parameters from URL
	year, err := strconv.Atoi(r.URL.Query().Get("year"))
	if err != nil {
		http.Error(w, "Invalid year parameter", http.StatusBadRequest)
		return
	}
	month, err := strconv.Atoi(r.URL.Query().Get("month"))
	if err != nil {
		http.Error(w, "Invalid month parameter", http.StatusBadRequest)
		return
	}
	dayValue, err := strconv.Atoi(r.URL.Query().Get("day"))
	if err != nil {
		http.Error(w, "Invalid day parameter", http.StatusBadRequest)
		return
	}

	// Get month data
	content, err := utils.GetMonth(userID, year, month)
	if err != nil {
		http.Error(w, fmt.Sprintf("Error retrieving month data: %v", err), http.StatusInternalServerError)
		return
	}

	// Default empty response
	dummy := map[string]any{
		"text":         "",
		"date_written": "",
		"files":        []any{},
		"tags":         []any{},
		"pins":         []any{},
	}

	// Check if days exist
	days, ok := content["days"].([]any)
	if !ok {
		utils.JSONResponse(w, http.StatusOK, dummy)
		return
	}

	// Find the day
	for _, dayInterface := range days {
		day, ok := dayInterface.(map[string]any)
		if !ok {
			continue
		}

		dayNum, ok := day["day"].(float64)
		if !ok || int(dayNum) != dayValue {
			continue
		}

		// Get encryption key
		encKey, err := utils.GetEncryptionKey(userID, derivedKey)
		if err != nil {
			http.Error(w, fmt.Sprintf("Error getting encryption key: %v", err), http.StatusInternalServerError)
			return
		}

		// Decrypt text and date_written
		text := ""
		dateWritten := ""
		historyAvailable := false

		if encryptedText, ok := day["text"].(string); ok && encryptedText != "" {
			decryptedText, err := utils.DecryptText(encryptedText, encKey)
			if err != nil {
				http.Error(w, fmt.Sprintf("Error decrypting text: %v", err), http.StatusInternalServerError)
				return
			}
			text = decryptedText
		}

		if encryptedDate, ok := day["date_written"].(string); ok && encryptedDate != "" {
			decryptedDate, err := utils.DecryptText(encryptedDate, encKey)
			if err != nil {
				http.Error(w, fmt.Sprintf("Error decrypting date_written: %v", err), http.StatusInternalServerError)
				return
			}
			dateWritten = decryptedDate
		}

		// Check for history
		if history, ok := day["history"].([]any); ok && len(history) > 0 {
			historyAvailable = true
		}

		// Decrypt filenames if files exist
		files := []any{}
		if filesList, ok := day["files"].([]any); ok {
			for _, fileInterface := range filesList {
				file, ok := fileInterface.(map[string]any)
				if !ok {
					continue
				}

				if encFilename, ok := file["enc_filename"].(string); ok {
					decryptedFilename, err := utils.DecryptText(encFilename, encKey)
					if err != nil {
						http.Error(w, fmt.Sprintf("Error decrypting filename: %v", err), http.StatusInternalServerError)
						return
					}
					fileCopy := make(map[string]any)
					for k, v := range file {
						fileCopy[k] = v
					}
					fileCopy["filename"] = decryptedFilename
					files = append(files, fileCopy)
				}
			}
		}

		// Get tags
		tags := []any{}
		if tagsList, ok := day["tags"].([]any); ok {
			tags = tagsList
		}

		decryptedPins := []any{}
		if pinsList, ok := day["pins"].([]any); ok {
			for _, pinInterface := range pinsList {
				pinObj, ok := pinInterface.(map[string]any)
				if !ok {
					continue
				}

				id := 0
				switch idVal := pinObj["id"].(type) {
				case float64:
					id = int(idVal)
				case int:
					id = idVal
				case string:
					parsed, err := strconv.Atoi(idVal)
					if err != nil {
						continue
					}
					id = parsed
				default:
					continue
				}

				encLat, ok := pinObj["lat"].(string)
				if !ok || encLat == "" {
					continue
				}
				encLon, ok := pinObj["lon"].(string)
				if !ok || encLon == "" {
					continue
				}
				encText, ok := pinObj["text"].(string)
				if !ok {
					continue
				}

				latStr, err := utils.DecryptText(encLat, encKey)
				if err != nil {
					http.Error(w, fmt.Sprintf("Error decrypting pin latitude: %v", err), http.StatusInternalServerError)
					return
				}
				lonStr, err := utils.DecryptText(encLon, encKey)
				if err != nil {
					http.Error(w, fmt.Sprintf("Error decrypting pin longitude: %v", err), http.StatusInternalServerError)
					return
				}
				textVal, err := utils.DecryptText(encText, encKey)
				if err != nil {
					http.Error(w, fmt.Sprintf("Error decrypting pin text: %v", err), http.StatusInternalServerError)
					return
				}

				lat, err := strconv.ParseFloat(latStr, 64)
				if err != nil {
					continue
				}
				lon, err := strconv.ParseFloat(lonStr, 64)
				if err != nil {
					continue
				}

				decryptedPins = append(decryptedPins, map[string]any{
					"id":   id,
					"lat":  lat,
					"lon":  lon,
					"text": textVal,
				})
			}
		}

		// Return log data
		utils.JSONResponse(w, http.StatusOK, map[string]any{
			"text":              text,
			"date_written":      dateWritten,
			"files":             files,
			"tags":              tags,
			"pins":              decryptedPins,
			"history_available": historyAvailable,
		})
		return
	}

	// If day not found, return empty response
	utils.JSONResponse(w, http.StatusOK, dummy)
}

// GetAllPins handles retrieving all pins across all available days.
// Response format (array):
//
//	[{
//	  "year": 2026,
//	  "month": 4,
//	  "day": 11,
//	  "pins": [
//	    {"id": 1, "lat": 51.5, "lon": -0.09, "text": "..."}
//	  ]
//	}]
func GetAllPins(w http.ResponseWriter, r *http.Request) {
	// Get user ID and derived key from context
	userID, ok := r.Context().Value(utils.UserIDKey).(int)
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	derivedKey, ok := r.Context().Value(utils.DerivedKeyKey).(string)
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	encKey, err := utils.GetEncryptionKey(userID, derivedKey)
	if err != nil {
		http.Error(w, fmt.Sprintf("Error getting encryption key: %v", err), http.StatusInternalServerError)
		return
	}

	userLock := utils.UserDataLock(userID)
	userLock.RLock()
	defer userLock.RUnlock()

	years, err := utils.GetYears(userID)
	if err != nil {
		http.Error(w, fmt.Sprintf("Error retrieving years: %v", err), http.StatusInternalServerError)
		return
	}

	allPins := make([]any, 0)

	for _, yearStr := range years {
		year, err := strconv.Atoi(yearStr)
		if err != nil {
			continue
		}

		months, err := utils.GetMonths(userID, yearStr)
		if err != nil {
			continue
		}

		for _, monthStr := range months {
			month, err := strconv.Atoi(monthStr)
			if err != nil {
				continue
			}

			content, err := utils.GetMonth(userID, year, month)
			if err != nil {
				continue
			}

			days, ok := content["days"].([]any)
			if !ok {
				continue
			}

			for _, dayInterface := range days {
				dayObj, ok := dayInterface.(map[string]any)
				if !ok {
					continue
				}

				day := 0
				switch dayVal := dayObj["day"].(type) {
				case float64:
					day = int(dayVal)
				case int:
					day = dayVal
				case string:
					parsed, err := strconv.Atoi(dayVal)
					if err != nil {
						continue
					}
					day = parsed
				default:
					continue
				}

				pinsList, ok := dayObj["pins"].([]any)
				if !ok || len(pinsList) == 0 {
					continue
				}

				decryptedPins := make([]any, 0, len(pinsList))
				for _, pinInterface := range pinsList {
					pinObj, ok := pinInterface.(map[string]any)
					if !ok {
						continue
					}

					id := 0
					switch idVal := pinObj["id"].(type) {
					case float64:
						id = int(idVal)
					case int:
						id = idVal
					case string:
						parsed, err := strconv.Atoi(idVal)
						if err != nil {
							continue
						}
						id = parsed
					default:
						continue
					}

					encLat, ok := pinObj["lat"].(string)
					if !ok || encLat == "" {
						continue
					}
					encLon, ok := pinObj["lon"].(string)
					if !ok || encLon == "" {
						continue
					}
					encText, ok := pinObj["text"].(string)
					if !ok {
						continue
					}

					latStr, err := utils.DecryptText(encLat, encKey)
					if err != nil {
						continue
					}
					lonStr, err := utils.DecryptText(encLon, encKey)
					if err != nil {
						continue
					}
					textVal, err := utils.DecryptText(encText, encKey)
					if err != nil {
						continue
					}

					lat, err := strconv.ParseFloat(latStr, 64)
					if err != nil {
						continue
					}
					lon, err := strconv.ParseFloat(lonStr, 64)
					if err != nil {
						continue
					}

					decryptedPins = append(decryptedPins, map[string]any{
						"id":   id,
						"lat":  lat,
						"lon":  lon,
						"text": textVal,
					})
				}

				if len(decryptedPins) == 0 {
					continue
				}

				allPins = append(allPins, map[string]any{
					"year":  year,
					"month": month,
					"day":   day,
					"pins":  decryptedPins,
				})
			}
		}
	}

	utils.JSONResponse(w, http.StatusOK, allPins)
}

// GetMarkedDays handles retrieving a month's logs
func GetMarkedDays(w http.ResponseWriter, r *http.Request) {
	// Get user ID and derived key from context
	userID, ok := r.Context().Value(utils.UserIDKey).(int)
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	// Get parameters from URL
	year, err := strconv.Atoi(r.URL.Query().Get("year"))
	if err != nil {
		http.Error(w, "Invalid year parameter", http.StatusBadRequest)
		return
	}
	month, err := strconv.Atoi(r.URL.Query().Get("month"))
	if err != nil {
		http.Error(w, "Invalid month parameter", http.StatusBadRequest)
		return
	}

	// Get month data
	content, err := utils.GetMonth(userID, year, month)
	if err != nil {
		http.Error(w, fmt.Sprintf("Error retrieving month data: %v", err), http.StatusInternalServerError)
		return
	}

	// Extract days with logs, files, and bookmarks
	daysWithLogs := []int{}
	daysWithFiles := []int{}
	daysBookmarked := []int{}

	if days, ok := content["days"].([]any); ok {
		for _, dayInterface := range days {
			day, ok := dayInterface.(map[string]any)
			if !ok {
				continue
			}

			dayNum, ok := day["day"].(float64)
			if !ok {
				continue
			}

			// Check for text
			if _, ok := day["text"].(string); ok {
				daysWithLogs = append(daysWithLogs, int(dayNum))
			}

			// Check for files
			if files, ok := day["files"].([]any); ok && len(files) > 0 {
				daysWithFiles = append(daysWithFiles, int(dayNum))
			}

			// Check if bookmarked
			if bookmarked, ok := day["isBookmarked"].(bool); ok && bookmarked {
				daysBookmarked = append(daysBookmarked, int(dayNum))
			}
		}
	}

	// Return month data
	utils.JSONResponse(w, http.StatusOK, map[string]any{
		"days_with_logs":  daysWithLogs,
		"days_with_files": daysWithFiles,
		"days_bookmarked": daysBookmarked,
	})
}

// BookmarkDay handles bookmarking a day
func BookmarkDay(w http.ResponseWriter, r *http.Request) {
	// Get user ID from context
	userID, ok := r.Context().Value(utils.UserIDKey).(int)
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	// Get parameters
	dayStr := r.URL.Query().Get("day")
	if dayStr == "" {
		http.Error(w, "Missing day parameter", http.StatusBadRequest)
		return
	}
	day, err := strconv.Atoi(dayStr)
	if err != nil {
		http.Error(w, "Invalid day parameter", http.StatusBadRequest)
		return
	}

	monthStr := r.URL.Query().Get("month")
	if monthStr == "" {
		http.Error(w, "Missing month parameter", http.StatusBadRequest)
		return
	}
	month, err := strconv.Atoi(monthStr)
	if err != nil {
		http.Error(w, "Invalid month parameter", http.StatusBadRequest)
		return
	}

	yearStr := r.URL.Query().Get("year")
	if yearStr == "" {
		http.Error(w, "Missing year parameter", http.StatusBadRequest)
		return
	}
	year, err := strconv.Atoi(yearStr)
	if err != nil {
		http.Error(w, "Invalid year parameter", http.StatusBadRequest)
		return
	}

	userLock := utils.UserDataLock(userID)
	userLock.Lock()
	defer userLock.Unlock()

	// Get month data
	content, err := utils.GetMonth(userID, year, month)
	if err != nil {
		http.Error(w, fmt.Sprintf("Error retrieving month data: %v", err), http.StatusInternalServerError)
		return
	}

	// Get or create days array
	days, ok := content["days"].([]any)
	if !ok {
		days = []any{}
	}

	// Find day
	dayFound := false
	bookmarked := true
	for i, dayInterface := range days {
		dayObj, ok := dayInterface.(map[string]any)
		if !ok {
			continue
		}

		dayNum, ok := dayObj["day"].(float64)
		if !ok || int(dayNum) != day {
			continue
		}

		// Day found, toggle bookmark
		dayFound = true
		if bookmark, ok := dayObj["isBookmarked"].(bool); ok && bookmark {
			dayObj["isBookmarked"] = false
			bookmarked = false
		} else {
			dayObj["isBookmarked"] = true
		}
		days[i] = dayObj
		break
	}

	if !dayFound {
		// Create new day with bookmark
		days = append(days, map[string]any{
			"day":          day,
			"isBookmarked": true,
		})
	}

	// Update days array
	content["days"] = days

	// Write month data
	if err := utils.WriteMonth(userID, year, month, content); err != nil {
		http.Error(w, fmt.Sprintf("Failed to bookmark day - error writing log: %v", err), http.StatusInternalServerError)
		return
	}

	// Return success
	utils.JSONResponse(w, http.StatusOK, map[string]any{
		"success":    true,
		"bookmarked": bookmarked,
	})
}

// GetALookBack handles retrieving logs from previous years on the same day
func GetALookBack(w http.ResponseWriter, r *http.Request) {
	// Get user ID and derived key from context
	userID, ok := r.Context().Value(utils.UserIDKey).(int)
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	derivedKey, ok := r.Context().Value(utils.DerivedKeyKey).(string)
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	// Get parameters from URL
	month, err := strconv.Atoi(r.URL.Query().Get("month"))
	if err != nil {
		http.Error(w, "Invalid month parameter", http.StatusBadRequest)
		return
	}
	day, err := strconv.Atoi(r.URL.Query().Get("day"))
	if err != nil {
		http.Error(w, "Invalid day parameter", http.StatusBadRequest)
		return
	}

	// Get query parameters
	lastYears := r.URL.Query().Get("last_years")
	if lastYears == "" {
		http.Error(w, "Missing last_years parameter", http.StatusBadRequest)
		return
	}

	// Parse years
	yearStr := strings.Split(lastYears, ",")
	years := []int{}
	currentYear, err := strconv.Atoi(r.URL.Query().Get("year"))
	if err != nil {
		http.Error(w, "Invalid year parameter", http.StatusBadRequest)
		return
	}

	for _, y := range yearStr {
		if val, err := strconv.Atoi(y); err == nil {
			years = append(years, currentYear-val)
		}
	}

	// Get encryption key
	encKey, err := utils.GetEncryptionKey(userID, derivedKey)
	if err != nil {
		http.Error(w, fmt.Sprintf("Error getting encryption key: %v", err), http.StatusInternalServerError)
		return
	}

	// Get logs from previous years
	results := []any{}
	for _, year := range years {
		content, err := utils.GetMonth(userID, year, month)
		if err != nil {
			continue
		}

		days, ok := content["days"].([]any)
		if !ok {
			continue
		}

		for _, dayInterface := range days {
			dayLog, ok := dayInterface.(map[string]any)
			if !ok {
				continue
			}

			dayNum, ok := dayLog["day"].(float64)
			if !ok || int(dayNum) != day {
				continue
			}

			text, ok := dayLog["text"].(string)
			if !ok || text == "" {
				continue
			}

			// Decrypt text
			decryptedText, err := utils.DecryptText(text, encKey)
			if err != nil {
				continue
			}

			results = append(results, map[string]any{
				"years_old": currentYear - year,
				"day":       day,
				"month":     month,
				"year":      year,
				"text":      decryptedText,
			})
			break
		}
	}

	// Return results
	utils.JSONResponse(w, http.StatusOK, results)
}

// LoadMonthForReading handles loading a month for reading
func LoadMonthForReading(w http.ResponseWriter, r *http.Request) {
	// Get user ID and derived key from context
	userID, ok := r.Context().Value(utils.UserIDKey).(int)
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	derivedKey, ok := r.Context().Value(utils.DerivedKeyKey).(string)
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	// Get parameters from URL
	monthStr := r.URL.Query().Get("month")
	if monthStr == "" {
		http.Error(w, "Missing month parameter", http.StatusBadRequest)
		return
	}
	month, err := strconv.Atoi(monthStr)
	if err != nil {
		http.Error(w, "Invalid month parameter", http.StatusBadRequest)
		return
	}

	yearStr := r.URL.Query().Get("year")
	if yearStr == "" {
		http.Error(w, "Missing year parameter", http.StatusBadRequest)
		return
	}
	year, err := strconv.Atoi(yearStr)
	if err != nil {
		http.Error(w, "Invalid year parameter", http.StatusBadRequest)
		return
	}

	// Get month data
	content, err := utils.GetMonth(userID, year, month)
	if err != nil {
		http.Error(w, fmt.Sprintf("Error retrieving month data: %v", err), http.StatusInternalServerError)
		return
	}

	// Get encryption key
	encKey, err := utils.GetEncryptionKey(userID, derivedKey)
	if err != nil {
		http.Error(w, fmt.Sprintf("Error getting encryption key: %v", err), http.StatusInternalServerError)
		return
	}

	// Check if days exist
	days, ok := content["days"].([]any)
	if !ok {
		utils.JSONResponse(w, http.StatusOK, []any{})
		return
	}

	// Process days
	result := []any{}
	for _, dayInterface := range days {
		day, ok := dayInterface.(map[string]any)
		if !ok {
			continue
		}

		dayNum, ok := day["day"].(float64)
		if !ok {
			continue
		}

		// Create result day
		resultDay := map[string]any{
			"day": int(dayNum),
		}

		// Decrypt text and date_written
		if text, ok := day["text"].(string); ok && text != "" {
			decryptedText, err := utils.DecryptText(text, encKey)
			if err != nil {
				http.Error(w, fmt.Sprintf("Error decrypting text: %v", err), http.StatusInternalServerError)
				return
			}
			resultDay["text"] = decryptedText

			if dateWritten, ok := day["date_written"].(string); ok && dateWritten != "" {
				decryptedDate, err := utils.DecryptText(dateWritten, encKey)
				if err != nil {
					http.Error(w, fmt.Sprintf("Error decrypting date_written: %v", err), http.StatusInternalServerError)
					return
				}
				resultDay["date_written"] = decryptedDate
			}
		}

		// Get tags
		if tags, ok := day["tags"].([]any); ok && len(tags) > 0 {
			resultDay["tags"] = tags
		}

		// Get pins
		if pins, ok := day["pins"].([]any); ok && len(pins) > 0 {
			decryptedPins := []any{}
			for _, pinInterface := range pins {
				pinObj, ok := pinInterface.(map[string]any)
				if !ok {
					continue
				}

				id := 0
				switch idVal := pinObj["id"].(type) {
				case float64:
					id = int(idVal)
				case int:
					id = idVal
				case string:
					parsed, err := strconv.Atoi(idVal)
					if err != nil {
						continue
					}
					id = parsed
				default:
					continue
				}

				encLat, ok := pinObj["lat"].(string)
				if !ok || encLat == "" {
					continue
				}
				encLon, ok := pinObj["lon"].(string)
				if !ok || encLon == "" {
					continue
				}
				encText, ok := pinObj["text"].(string)
				if !ok {
					continue
				}

				latStr, err := utils.DecryptText(encLat, encKey)
				if err != nil {
					http.Error(w, fmt.Sprintf("Error decrypting pin latitude: %v", err), http.StatusInternalServerError)
					return
				}
				lonStr, err := utils.DecryptText(encLon, encKey)
				if err != nil {
					http.Error(w, fmt.Sprintf("Error decrypting pin longitude: %v", err), http.StatusInternalServerError)
					return
				}
				textVal, err := utils.DecryptText(encText, encKey)
				if err != nil {
					http.Error(w, fmt.Sprintf("Error decrypting pin text: %v", err), http.StatusInternalServerError)
					return
				}

				lat, err := strconv.ParseFloat(latStr, 64)
				if err != nil {
					continue
				}
				lon, err := strconv.ParseFloat(lonStr, 64)
				if err != nil {
					continue
				}

				decryptedPins = append(decryptedPins, map[string]any{
					"id":   id,
					"lat":  lat,
					"lon":  lon,
					"text": textVal,
				})
			}
			resultDay["pins"] = decryptedPins
		}

		// Decrypt filenames if files exist
		if filesList, ok := day["files"].([]any); ok && len(filesList) > 0 {
			files := []any{}
			for _, fileInterface := range filesList {
				file, ok := fileInterface.(map[string]any)
				if !ok {
					continue
				}

				if encFilename, ok := file["enc_filename"].(string); ok {
					decryptedFilename, err := utils.DecryptText(encFilename, encKey)
					if err != nil {
						http.Error(w, fmt.Sprintf("Error decrypting filename: %v", err), http.StatusInternalServerError)
						return
					}
					fileCopy := make(map[string]any)
					for k, v := range file {
						fileCopy[k] = v
					}
					fileCopy["filename"] = decryptedFilename
					files = append(files, fileCopy)
				}
			}
			resultDay["files"] = files
		}

		// Add day to result if it has content
		if _, hasText := resultDay["text"]; hasText {
			result = append(result, resultDay)
		} else if _, hasFiles := resultDay["files"]; hasFiles {
			result = append(result, resultDay)
		} else if _, hasTags := resultDay["tags"]; hasTags {
			result = append(result, resultDay)
		}
	}

	// Return result
	utils.JSONResponse(w, http.StatusOK, result)
}

// GetHistory handles retrieving log history
func GetHistory(w http.ResponseWriter, r *http.Request) {
	// Get user ID and derived key from context
	userID, ok := r.Context().Value(utils.UserIDKey).(int)
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	derivedKey, ok := r.Context().Value(utils.DerivedKeyKey).(string)
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	// Get parameters
	dayStr := r.URL.Query().Get("day")
	if dayStr == "" {
		http.Error(w, "Missing day parameter", http.StatusBadRequest)
		return
	}
	day, err := strconv.Atoi(dayStr)
	if err != nil {
		http.Error(w, "Invalid day parameter", http.StatusBadRequest)
		return
	}

	monthStr := r.URL.Query().Get("month")
	if monthStr == "" {
		http.Error(w, "Missing month parameter", http.StatusBadRequest)
		return
	}
	month, err := strconv.Atoi(monthStr)
	if err != nil {
		http.Error(w, "Invalid month parameter", http.StatusBadRequest)
		return
	}

	yearStr := r.URL.Query().Get("year")
	if yearStr == "" {
		http.Error(w, "Missing year parameter", http.StatusBadRequest)
		return
	}
	year, err := strconv.Atoi(yearStr)
	if err != nil {
		http.Error(w, "Invalid year parameter", http.StatusBadRequest)
		return
	}

	// Get encryption key
	encKey, err := utils.GetEncryptionKey(userID, derivedKey)
	if err != nil {
		http.Error(w, fmt.Sprintf("Error getting encryption key: %v", err), http.StatusInternalServerError)
		return
	}

	// Get month data
	content, err := utils.GetMonth(userID, year, month)
	if err != nil {
		http.Error(w, fmt.Sprintf("Error retrieving month data: %v", err), http.StatusInternalServerError)
		return
	}

	// Check if days exist
	days, ok := content["days"].([]any)
	if !ok {
		utils.JSONResponse(w, http.StatusOK, []any{})
		return
	}

	// Find day
	for _, dayInterface := range days {
		dayObj, ok := dayInterface.(map[string]any)
		if !ok {
			continue
		}

		dayNum, ok := dayObj["day"].(float64)
		if !ok || int(dayNum) != day {
			continue
		}

		// Check for history
		history, ok := dayObj["history"].([]any)
		if !ok || len(history) == 0 {
			utils.JSONResponse(w, http.StatusOK, []any{})
			return
		}

		// Decrypt history entries
		result := []any{}
		for _, historyInterface := range history {
			historyEntry, ok := historyInterface.(map[string]any)
			if !ok {
				continue
			}

			text, ok := historyEntry["text"].(string)
			if !ok {
				continue
			}

			dateWritten, ok := historyEntry["date_written"].(string)
			if !ok {
				continue
			}

			// Decrypt text and date
			decryptedText, err := utils.DecryptText(text, encKey)
			if err != nil {
				http.Error(w, fmt.Sprintf("Error decrypting history text: %v", err), http.StatusInternalServerError)
				return
			}

			decryptedDate, err := utils.DecryptText(dateWritten, encKey)
			if err != nil {
				http.Error(w, fmt.Sprintf("Error decrypting history date: %v", err), http.StatusInternalServerError)
				return
			}

			result = append(result, map[string]any{
				"text":         decryptedText,
				"date_written": decryptedDate,
			})
		}

		// Return history
		utils.JSONResponse(w, http.StatusOK, result)
		return
	}

	// Day not found
	utils.JSONResponse(w, http.StatusOK, []any{})
}

// DeleteDay deletes all data of the specified day
// Also delete files, that might be uploaded
func DeleteDay(w http.ResponseWriter, r *http.Request) {
	// Get user ID from context
	userID, ok := r.Context().Value(utils.UserIDKey).(int)
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	// Get parameters from URL
	year, err := strconv.Atoi(r.URL.Query().Get("year"))
	if err != nil {
		http.Error(w, "Invalid year parameter", http.StatusBadRequest)
		return
	}
	month, err := strconv.Atoi(r.URL.Query().Get("month"))
	if err != nil {
		http.Error(w, "Invalid month parameter", http.StatusBadRequest)
		return
	}
	dayValue, err := strconv.Atoi(r.URL.Query().Get("day"))
	if err != nil {
		http.Error(w, "Invalid day parameter", http.StatusBadRequest)
		return
	}

	userLock := utils.UserDataLock(userID)
	userLock.Lock()
	defer userLock.Unlock()

	// Get month data
	content, err := utils.GetMonth(userID, year, month)
	if err != nil {
		http.Error(w, fmt.Sprintf("Error retrieving month data: %v", err), http.StatusInternalServerError)
		return
	}

	days, ok := content["days"].([]any)
	if !ok {
		utils.JSONResponse(w, http.StatusOK, map[string]bool{"success": true})
		return
	}

	for i, dayInterface := range days {
		day, ok := dayInterface.(map[string]any)
		if !ok {
			continue
		}

		dayNum, ok := day["day"].(float64)
		if !ok || int(dayNum) != dayValue {
			continue
		}

		// Delete associated files before removing the day entry
		if filesList, ok := day["files"].([]any); ok && len(filesList) > 0 {
			for _, fileInterface := range filesList {
				file, ok := fileInterface.(map[string]any)
				if !ok {
					continue
				}

				if fileID, ok := file["uuid_filename"].(string); ok {
					// Delete the actual file from the filesystem
					err := utils.RemoveFile(userID, fileID)
					if err != nil {
						utils.Logger.Printf("Warning: Failed to delete file %s for user %d: %v", fileID, userID, err)
						// Continue with deletion even if file removal fails
					}
				}
			}
		}

		// Remove the day from the days array
		days = append(days[:i], days[i+1:]...)
		content["days"] = days

		if err := utils.WriteMonth(userID, year, month, content); err != nil {
			http.Error(w, fmt.Sprintf("Error writing month data: %v", err), http.StatusInternalServerError)
			return
		}

		utils.JSONResponse(w, http.StatusOK, map[string]bool{"success": true})
		return
	}

	utils.JSONResponse(w, http.StatusOK, map[string]bool{"success": true})
}
