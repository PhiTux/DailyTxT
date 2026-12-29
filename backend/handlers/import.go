package handlers

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/phitux/dailytxt/backend/utils"
)

// Limits for the uncompressed content of an imported zip file. A tiny zip file can contain
// gigabytes of data ("zip bomb"). Every entry is read into memory as a whole.
const (
	importMaxFileSize = 500 << 20 // same as for a single upload
	importMaxJSONSize = 50 << 20  // needs a multiple of this in memory when decoded
	importMaxRatio    = 10        // the limits are raised to this multiple of the compressed size
)

// checkImportSize checks the uncompressed sizes before anything is read or written.
// Everything below the fixed limits is accepted, no matter how well it is compressed.
// The sizes in the zip header can be trusted: archive/zip returns an error when
// an entry contains more data than declared.
func checkImportSize(zipReader *zip.Reader, zipSize int64) error {
	// The same amount of data could be imported without any compression
	maxTotal := uint64(max(utils.Settings.MaxImportSize(), zipSize*importMaxRatio))
	var total uint64
	for _, f := range zipReader.File {
		limit := uint64(importMaxJSONSize)
		if strings.HasPrefix(f.Name, "files/") {
			limit = importMaxFileSize
		}
		compressed := min(f.CompressedSize64, uint64(zipSize)) // do not trust this size
		limit = max(limit, compressed*importMaxRatio)
		if f.UncompressedSize64 > limit {
			return fmt.Errorf("%q in the zip file is too large (max. %s)", f.Name, utils.FormatSize(int64(limit)))
		}
		total += f.UncompressedSize64
		if total > maxTotal {
			return fmt.Errorf("the uncompressed content of the zip file is too large (max. %s)", utils.FormatSize(int64(maxTotal)))
		}
	}
	return nil
}

// decryptHistory returns the history of a day with decrypted texts.
// Without a key, the texts are expected to be unencrypted.
func decryptHistory(day map[string]any, key string) []historyText {
	var result []historyText
	entries, _ := day["history"].([]any)
	for _, e := range entries {
		entry, ok := e.(map[string]any)
		if !ok {
			continue
		}
		text, _ := entry["text"].(string)
		date, _ := entry["date_written"].(string)
		if key != "" {
			text, _ = utils.DecryptText(text, key)
			date, _ = utils.DecryptText(date, key)
		}
		if text != "" {
			result = append(result, historyText{Text: text, DateWritten: date})
		}
	}
	return result
}

// historyText is an older version of a log (unencrypted)
type historyText struct {
	Text        string
	DateWritten string
}

// appendHistory encrypts the imported entries and appends them to the existing history (already
// encrypted with the same key). Entries that already exist are skipped, e.g. on a repeated import.
func appendHistory(history []any, imported []historyText, key string) ([]any, error) {
	if len(imported) == 0 {
		return history, nil
	}

	seen := make(map[historyText]bool)
	for _, h := range decryptHistory(map[string]any{"history": history}, key) {
		seen[h] = true
	}
	version := 0
	for _, h := range history {
		if entry, ok := h.(map[string]any); ok {
			if v, ok := entry["version"].(float64); ok {
				version = max(version, int(v))
			}
		}
	}

	for _, h := range imported {
		if seen[h] {
			continue
		}
		seen[h] = true

		encText, err := utils.EncryptText(h.Text, key)
		if err != nil {
			return nil, err
		}
		encDate, err := utils.EncryptText(h.DateWritten, key)
		if err != nil {
			return nil, err
		}
		version++
		history = append(history, map[string]any{
			"version":      float64(version),
			"text":         encText,
			"date_written": encDate,
		})
	}
	return history, nil
}

// ImportData handles the import of user data
func ImportData(w http.ResponseWriter, r *http.Request) {
	// 1. Auth check
	val := r.Context().Value(utils.UserIDKey)
	if val == nil {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	userID, ok := val.(int)
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	valKey := r.Context().Value(utils.DerivedKeyKey)
	if valKey == nil {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	derivedKey, ok := valKey.(string)
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	// 2. Parse Multipart
	// Up to 50 MB will be kept in memory, rest will be stored in temp files
	if err := r.ParseMultipartForm(50 << 20); err != nil {
		http.Error(w, fmt.Sprintf("Error parsing form: %v", err), http.StatusBadRequest)
		return
	}
	// The temp files contain unencrypted data! net/http does not delete them here,
	// because RequireAuth passes on a copy of the request.
	defer r.MultipartForm.RemoveAll()

	file, fileHeader, err := r.FormFile("file")
	if err != nil {
		http.Error(w, "Missing file part", http.StatusBadRequest)
		return
	}
	defer file.Close()

	encryptedStr := r.FormValue("encrypted")
	isEncrypted := encryptedStr == "true"
	password := r.FormValue("password")

	// Helpers for safe extraction
	getString := func(m map[string]any, key string) string {
		if v, ok := m[key].(string); ok {
			return v
		}
		return ""
	}
	getFloat64 := func(m map[string]any, key string) float64 {
		if v, ok := m[key].(float64); ok {
			return v
		}
		return 0
	}
	coordKey := func(lat, lon float64) string {
		return fmt.Sprintf("%.10f,%.10f", lat, lon)
	}
	parseStoredPinCoord := func(raw any, key string) (float64, bool) {
		switch v := raw.(type) {
		case float64:
			return v, true
		case string:
			coordStr := v
			if key != "" {
				decrypted, err := utils.DecryptText(v, key)
				if err != nil {
					return 0, false
				}
				coordStr = decrypted
			}
			coord, err := strconv.ParseFloat(coordStr, 64)
			if err != nil {
				return 0, false
			}
			return coord, true
		default:
			return 0, false
		}
	}

	// 3. Open Zip
	// Read directly from the (temp) file, because backups can be larger than the available memory
	zipReader, err := zip.NewReader(file, fileHeader.Size)
	if err != nil {
		http.Error(w, "Invalid zip file", http.StatusBadRequest)
		return
	}
	if err := checkImportSize(zipReader, fileHeader.Size); err != nil {
		http.Error(w, err.Error(), http.StatusRequestEntityTooLarge)
		return
	}

	// 4. Secure Key Derivation (Check Password/Backup codes)
	var importKey string
	var importEncKey string

	if isEncrypted {

		// Find user.json
		var userFile *zip.File
		for _, f := range zipReader.File {
			if f.Name == "user.json" {
				userFile = f
				break
			}
		}

		if userFile == nil {
			http.Error(w, "Invalid backup: user.json missing", http.StatusBadRequest)
			return
		}

		rc, err := userFile.Open()
		if err != nil {
			http.Error(w, "Error opening user.json", http.StatusInternalServerError)
			return
		}

		var userMap map[string]any
		if err := json.NewDecoder(rc).Decode(&userMap); err != nil {
			rc.Close()
			http.Error(w, "Invalid user.json format", http.StatusBadRequest)
			return
		}
		rc.Close()

		storedHash := getString(userMap, "password")
		if storedHash == "" {
			http.Error(w, "Invalid user.json: password missing", http.StatusBadRequest)
			return
		}

		salt := getString(userMap, "salt")

		// Extract encrypted encryption key from userMap
		encEncKey := getString(userMap, "enc_enc_key")
		if encEncKey == "" {
			http.Error(w, "Invalid backup: enc_enc_key missing", http.StatusBadRequest)
			return
		}

		// Verify password
		found := false
		if utils.VerifyPassword(password, storedHash) {
			// Password correct
			dkBytes, err := utils.DeriveKeyFromPassword(password, salt)
			if err != nil {
				http.Error(w, "Error deriving key", http.StatusInternalServerError)
				return
			}
			importKey = base64.StdEncoding.EncodeToString(dkBytes)
			found = true
		} else {
			// Check backup codes
			if codes, ok := userMap["backup_codes"].([]any); ok {
				// Never check more codes than the app generates, to limit the
				// CPU cost an uploaded (attacker-controlled) backup can cause
				if len(codes) > utils.MaxBackupCodes {
					codes = codes[:utils.MaxBackupCodes]
				}
				for _, c := range codes {
					codeMap, ok := c.(map[string]any)
					if !ok {
						continue
					}
					codeHash := getString(codeMap, "password")
					if utils.VerifyPassword(password, codeHash) {
						// Match!
						codeSalt := getString(codeMap, "salt")
						encDerKey := getString(codeMap, "enc_derived_key")

						// Derive temp key from backup code
						tempKeyBytes, err := utils.DeriveKeyFromPassword(password, codeSalt)
						if err != nil {
							continue
						}

						// Decrypt the stored derived_key using the temp key
						// Using URLEncoding here as per security.go logic for backup codes
						decryptedKey, err := utils.DecryptText(encDerKey, base64.URLEncoding.EncodeToString(tempKeyBytes))
						if err == nil {
							importKey = decryptedKey
							found = true
							break
						}
					}
				}
			}
		}

		if !found {
			http.Error(w, "Invalid password or backup code", http.StatusBadRequest)
			return
		}

		// Now that we have the imported derived_key, decrypt enc_enc_key

		// Decode derived key
		derivedKeyBytes, err := base64.StdEncoding.DecodeString(importKey)
		if err != nil {
			http.Error(w, "error decoding derived key", http.StatusInternalServerError)
			return
		}

		// Create Fernet cipher
		aead, err := utils.CreateAEAD(derivedKeyBytes)
		if err != nil {
			http.Error(w, "error creating cipher", http.StatusInternalServerError)
			return
		}

		// Decode encrypted key
		encEncKeyBytes, err := base64.StdEncoding.DecodeString(encEncKey)
		if err != nil {
			http.Error(w, "error decoding encrypted key", http.StatusInternalServerError)
			return
		}

		// Extract nonce from encrypted key
		if len(encEncKeyBytes) < aead.NonceSize() {
			http.Error(w, "encrypted key too short", http.StatusInternalServerError)
			return
		}
		nonce, encKeyBytes := encEncKeyBytes[:aead.NonceSize()], encEncKeyBytes[aead.NonceSize():]

		// Decrypt key
		keyBytes, err := aead.Open(nil, nonce, encKeyBytes, nil)
		if err != nil {
			http.Error(w, "error decrypting key", http.StatusInternalServerError)
			return
		}

		// Return base64-encoded key
		importEncKey = base64.URLEncoding.EncodeToString(keyBytes)
	}

	// Prepare current user encryption key
	currentEncKey, err := utils.GetEncryptionKey(userID, derivedKey)
	if err != nil {
		http.Error(w, "Error getting encryption key", http.StatusInternalServerError)
		return
	}

	userLock := utils.UserDataLock(userID)
	userLock.Lock()
	defer userLock.Unlock()

	// 5. Process Tags

	// Map OldID -> NewID
	tagIDMap := make(map[int]int)

	// Load current tags
	currentTagsRaw, err := utils.GetTags(userID)
	if err != nil {
		http.Error(w, "Error loading tags", http.StatusInternalServerError)
		return
	}

	// If empty init
	if currentTagsRaw["tags"] == nil {
		currentTagsRaw["tags"] = []any{}
		currentTagsRaw["next_id"] = float64(1)
	}

	// Read imported tags
	var importedTagsFile *zip.File
	for _, f := range zipReader.File {
		if f.Name == "tags.json" {
			importedTagsFile = f
			break
		}
	}

	if importedTagsFile != nil {
		rc, _ := importedTagsFile.Open()
		var importedTagsMap map[string]any
		json.NewDecoder(rc).Decode(&importedTagsMap) // Ignore errors
		rc.Close()

		if iTags, ok := importedTagsMap["tags"].([]any); ok {
			cTags := currentTagsRaw["tags"].([]any)
			nextID := int(currentTagsRaw["next_id"].(float64))

			for _, t := range iTags {
				tag := t.(map[string]any)
				oldID := int(getFloat64(tag, "id"))

				// Decrypt properties if needed
				name := getString(tag, "name")
				color := getString(tag, "color")
				icon := getString(tag, "icon")

				if isEncrypted {
					name, _ = utils.DecryptText(name, importEncKey)
					color, _ = utils.DecryptText(color, importEncKey)
					icon, _ = utils.DecryptText(icon, importEncKey)
				}

				// Decrypt existing tags to compare (expensive but necessary)

				// Find duplicate
				var matchID int
				found := false
				for _, cur := range cTags {
					curTag := cur.(map[string]any)
					cName, _ := utils.DecryptText(getString(curTag, "name"), currentEncKey)

					if cName == name {
						matchID = int(getFloat64(curTag, "id"))
						found = true
						break
					}
				}

				if found {
					tagIDMap[oldID] = matchID
				} else {
					// Create new
					newID := nextID
					nextID++
					tagIDMap[oldID] = newID

					// Re-encrypt
					encName, _ := utils.EncryptText(name, currentEncKey)
					encColor, _ := utils.EncryptText(color, currentEncKey)
					encIcon, _ := utils.EncryptText(icon, currentEncKey)

					newTag := map[string]any{
						"id":    float64(newID),
						"name":  encName,
						"color": encColor,
						"icon":  encIcon,
					}
					cTags = append(cTags, newTag)
				}
			}
			currentTagsRaw["tags"] = cTags
			currentTagsRaw["next_id"] = float64(nextID)
			if err := utils.WriteTags(userID, currentTagsRaw); err != nil {
				http.Error(w, "Error writing tags, the import is incomplete", http.StatusInternalServerError)
				return
			}
		}
	}

	// 6. Process Files
	// Map FileKey -> NewUUID and Size
	// FileKey: UUID (if encrypted imp) OR Filename (if decrypted imp)
	type importedFile struct {
		NewUUID string
		Size    int64
	}
	fileMap := make(map[string]importedFile)
	contentHashToUUID := make(map[string]string)

	// Prime hash map with already existing user files so identical imported content
	// can reuse current files instead of creating duplicates.
	existingFilesDir := filepath.Join(utils.Settings.DataPath, strconv.Itoa(userID), "files")
	if existingFileEntries, err := os.ReadDir(existingFilesDir); err == nil {
		for _, existing := range existingFileEntries {
			if existing.IsDir() {
				continue
			}
			uuid := existing.Name()
			raw, err := utils.ReadFile(userID, uuid)
			if err != nil {
				continue
			}
			decrypted, err := utils.DecryptFile(raw, currentEncKey)
			if err != nil {
				continue
			}
			sum := sha256.Sum256(decrypted)
			hash := hex.EncodeToString(sum[:])
			if _, exists := contentHashToUUID[hash]; !exists {
				contentHashToUUID[hash] = uuid
			}
		}
	}

	for _, f := range zipReader.File {
		if strings.HasPrefix(f.Name, "files/") && !f.FileInfo().IsDir() {
			fname := filepath.Base(f.Name)
			// Skip dotfiles (Mac artifacts etc)
			if strings.HasPrefix(fname, ".") {
				continue
			}

			// Read content
			rc, err := f.Open()
			if err != nil {
				utils.Logger.Printf("Error opening zip file %s: %v", f.Name, err)
				continue
			}

			content, err := utils.ReadAllSized(rc, int64(f.UncompressedSize64))
			rc.Close()
			if err != nil {
				utils.Logger.Printf("Error reading zip file %s: %v", f.Name, err)
				continue
			}

			// Decrypt if needed
			var finalContent []byte
			if isEncrypted {
				// If encrypted import, file on disk (and in zip) is encrypted.
				// We must decrypt it with importEncKey
				dec, err := utils.DecryptFile(content, importEncKey)
				if err != nil {
					utils.Logger.Printf("Error decrypting imported file %s: %v", fname, err)
					// skip or error?
					continue
				}
				finalContent = dec
				// fname is UUID in encrypted imports
			} else {
				// Decrypted import: content is plain.
				finalContent = content
				// fname is filename in decrypted imports
			}

			sum := sha256.Sum256(finalContent)
			hash := hex.EncodeToString(sum[:])
			if existingUUID, exists := contentHashToUUID[hash]; exists {
				fileMap[fname] = importedFile{NewUUID: existingUUID, Size: int64(len(finalContent))}
				continue
			}

			// Generate new UUID only for genuinely new file content.
			newUUID, _ := utils.GenerateUUID()

			// Write
			encContent, err := utils.EncryptFile(finalContent, currentEncKey)
			if err != nil {
				utils.Logger.Printf("Error encrypting new file: %v", err)
				continue
			}

			if err := utils.WriteFile(encContent, userID, newUUID); err != nil {
				utils.Logger.Printf("Error writing file %s: %v", newUUID, err)
				continue
			}

			fileMap[fname] = importedFile{NewUUID: newUUID, Size: int64(len(finalContent))}
			contentHashToUUID[hash] = newUUID
		}
	}

	// 7. Process Logs
	for _, f := range zipReader.File {
		// Match YYYY/MM.json
		if strings.HasSuffix(f.Name, ".json") && strings.Contains(f.Name, "/") && !strings.Contains(f.Name, "files/") {
			// Validate it looks like YYYY/MM.json
			parts := strings.Split(f.Name, "/")
			if len(parts) != 2 {
				continue
			} // simple check
			yearStr := parts[0]
			monthStr := strings.TrimSuffix(parts[1], ".json")
			year, err1 := strconv.Atoi(yearStr)
			month, err2 := strconv.Atoi(monthStr)

			if err1 == nil && err2 == nil {
				// Process Month
				rc, _ := f.Open()
				var mData map[string]any
				json.NewDecoder(rc).Decode(&mData)
				rc.Close()

				days, _ := mData["days"].([]any)

				// Load existing month
				currentMonthData, _ := utils.GetMonth(userID, year, month)
				if currentMonthData["days"] == nil {
					currentMonthData["days"] = []any{}
				}
				cDays := currentMonthData["days"].([]any)

				for _, d := range days {
					importDay := d.(map[string]any)
					dayNum := int(getFloat64(importDay, "day"))

					// Decrypt Import Day
					var plainText, plainDate string

					if isEncrypted {
						plainText, _ = utils.DecryptText(getString(importDay, "text"), importEncKey)
						plainDate, _ = utils.DecryptText(getString(importDay, "date_written"), importEncKey)
					} else {
						plainText = getString(importDay, "text")
						plainDate = getString(importDay, "date_written")
					}

					// Handle Files:
					// We map imported file references to newly generated UUIDs of files
					// that were already written in step 6.
					var newFiles []any
					seenFileUUIDs := make(map[string]bool)
					if files, ok := importDay["files"].([]any); ok {
						for _, fi := range files {
							fMap := fi.(map[string]any)

							// Find key
							var key string
							var originalFilename string

							if isEncrypted {
								// Encrypted Import: has uuid and enc_filename
								key = getString(fMap, "uuid_filename")
								encName := getString(fMap, "enc_filename")
								originalFilename, _ = utils.DecryptText(encName, importEncKey)
							} else {
								// Decrypted Import: has filename
								key = getString(fMap, "filename")
								originalFilename = key // plain
							}

							if fileInfo, exists := fileMap[key]; exists {
								// Match found
								if seenFileUUIDs[fileInfo.NewUUID] {
									continue
								}
								seenFileUUIDs[fileInfo.NewUUID] = true
								newEncName, _ := utils.EncryptText(originalFilename, currentEncKey)

								newFiles = append(newFiles, map[string]any{
									"uuid_filename": fileInfo.NewUUID,
									"enc_filename":  newEncName,
									"size":          fileInfo.Size,
								})
							}
						}
					}

					if len(newFiles) > 0 {
						importDay["files"] = newFiles
					} else {
						delete(importDay, "files")
					}

					// Handle Tags:
					// Imported tag IDs are remapped to current user tag IDs via tagIDMap.
					var newTagIDs []any
					if tags, ok := importDay["tags"].([]any); ok {
						for _, tid := range tags {
							oldID := int(tid.(float64))
							if newID, ok := tagIDMap[oldID]; ok {
								newTagIDs = append(newTagIDs, float64(newID))
							}
						}
					}

					if len(newTagIDs) > 0 {
						importDay["tags"] = newTagIDs
					} else {
						delete(importDay, "tags")
					}

					// Handle Pins:
					// 1) Normalize input (encrypted/decrypted backup)
					// 2) Re-encrypt with currentEncKey
					// 3) Reassign sequential IDs per day
					var newPins []any
					seenPinCoords := make(map[string]bool)
					if pins, ok := importDay["pins"].([]any); ok {
						newPins = make([]any, 0, len(pins))
						for _, pinInterface := range pins {
							pinMap, ok := pinInterface.(map[string]any)
							if !ok {
								continue
							}

							plainPinText := getString(pinMap, "text")
							if isEncrypted {
								plainPinText, _ = utils.DecryptText(plainPinText, importEncKey)
							}
							if plainPinText == "" {
								continue
							}

							// Coordinates in backups can be either plaintext float64 or strings
							// (encrypted backups store encrypted strings).
							parseCoordinate := func(raw any) (float64, bool) {
								switch v := raw.(type) {
								case float64:
									return v, true
								case string:
									coordStr := v
									if isEncrypted {
										decrypted, err := utils.DecryptText(v, importEncKey)
										if err != nil {
											return 0, false
										}
										coordStr = decrypted
									}
									coord, err := strconv.ParseFloat(coordStr, 64)
									if err != nil {
										return 0, false
									}
									return coord, true
								default:
									return 0, false
								}
							}

							lat, okLat := parseCoordinate(pinMap["lat"])
							lon, okLon := parseCoordinate(pinMap["lon"])
							if !okLat || !okLon {
								continue
							}
							key := coordKey(lat, lon)
							if seenPinCoords[key] {
								continue
							}
							seenPinCoords[key] = true

							encPinText, err := utils.EncryptText(plainPinText, currentEncKey)
							if err != nil {
								continue
							}
							encLat, err := utils.EncryptText(strconv.FormatFloat(lat, 'f', -1, 64), currentEncKey)
							if err != nil {
								continue
							}
							encLon, err := utils.EncryptText(strconv.FormatFloat(lon, 'f', -1, 64), currentEncKey)
							if err != nil {
								continue
							}

							// Persist pin in the internal encrypted storage format used by logs.
							newPin := map[string]any{
								"text": encPinText,
								"lat":  encLat,
								"lon":  encLon,
							}

							if idVal, ok := pinMap["id"]; ok {
								switch id := idVal.(type) {
								case float64:
									newPin["id"] = id
								case int:
									newPin["id"] = float64(id)
								case string:
									if parsed, err := strconv.Atoi(id); err == nil {
										newPin["id"] = float64(parsed)
									}
								}
							}

							newPins = append(newPins, newPin)
						}
					}

					// Normalize IDs to avoid collisions after merges/imports from different sources.
					if len(newPins) > 0 {
						for idx, p := range newPins {
							if pMap, ok := p.(map[string]any); ok {
								pMap["id"] = float64(idx + 1)
								newPins[idx] = pMap
							}
						}
						importDay["pins"] = newPins
					} else {
						delete(importDay, "pins")
					}

					// Re-Encrypt Text/Date
					if plainText != "" {
						encText, _ := utils.EncryptText(plainText, currentEncKey)
						importDay["text"] = encText
					} else {
						delete(importDay, "text")
					}

					if plainDate != "" {
						encDate, _ := utils.EncryptText(plainDate, currentEncKey)
						importDay["date_written"] = encDate
					} else {
						delete(importDay, "date_written")
					}

					// The imported history is encrypted and added after merging the day
					historyKey := ""
					if isEncrypted {
						historyKey = importEncKey
					}
					importedHistory := decryptHistory(importDay, historyKey)
					delete(importDay, "history")

					// Merge into existing month data:
					// if day already exists, imported data becomes current main day content.
					foundDay := false
					for i, cd := range cDays {
						cDay := cd.(map[string]any)
						if int(getFloat64(cDay, "day")) == dayNum {
							// Exists - Move to History
							foundDay = true

							cText := getString(cDay, "text")
							if cText != "" {
								// Imported data becomes MAIN. Old main becomes history.

								var history []any
								if h, ok := cDay["history"].([]any); ok {
									history = h
								} else {
									history = []any{}
								}

								// Add current main to history
								maxVer := 0
								for _, h := range history {
									if v, ok := h.(map[string]any)["version"].(float64); ok && int(v) > maxVer {
										maxVer = int(v)
									}
								}

								history = append(history, map[string]any{
									"version":      float64(maxVer + 1),
									"text":         cDay["text"],
									"date_written": cDay["date_written"],
								})

								importDay["history"] = history

							} else {
								// Keep old history if any
								if h, ok := cDay["history"].([]any); ok {
									importDay["history"] = h
								}
							}

							// Keep existing files by appending them to imported files,
							// but avoid duplicate UUID references.
							if cFiles, ok := cDay["files"].([]any); ok {
								var impFiles []any
								if f, ok := importDay["files"].([]any); ok {
									impFiles = f
								}

								seenFileUUIDsMerge := make(map[string]bool)
								for _, f := range impFiles {
									if fMap, ok := f.(map[string]any); ok {
										uuid := getString(fMap, "uuid_filename")
										if uuid == "" {
											uuid = getString(fMap, "uuid")
										}
										if uuid != "" {
											seenFileUUIDsMerge[uuid] = true
										}
									}
								}

								for _, cf := range cFiles {
									cFileMap, ok := cf.(map[string]any)
									if !ok {
										continue
									}
									uuid := getString(cFileMap, "uuid_filename")
									if uuid == "" {
										uuid = getString(cFileMap, "uuid")
									}
									if uuid != "" && seenFileUUIDsMerge[uuid] {
										continue
									}
									if uuid != "" {
										seenFileUUIDsMerge[uuid] = true
									}
									impFiles = append(impFiles, cFileMap)
								}
								importDay["files"] = impFiles
							}

							// Keep existing pins by appending them to imported pins,
							// then normalize IDs again to keep deterministic ordering.
							if cPins, ok := cDay["pins"].([]any); ok {
								var impPins []any
								if p, ok := importDay["pins"].([]any); ok {
									impPins = p
								}

								seenMergedCoords := make(map[string]bool)
								for _, p := range impPins {
									if pMap, ok := p.(map[string]any); ok {
										lat, okLat := parseStoredPinCoord(pMap["lat"], currentEncKey)
										lon, okLon := parseStoredPinCoord(pMap["lon"], currentEncKey)
										if okLat && okLon {
											seenMergedCoords[coordKey(lat, lon)] = true
										}
									}
								}

								for _, cp := range cPins {
									cPinMap, ok := cp.(map[string]any)
									if !ok {
										continue
									}
									lat, okLat := parseStoredPinCoord(cPinMap["lat"], currentEncKey)
									lon, okLon := parseStoredPinCoord(cPinMap["lon"], currentEncKey)
									if !okLat || !okLon {
										continue
									}
									key := coordKey(lat, lon)
									if seenMergedCoords[key] {
										continue
									}
									seenMergedCoords[key] = true
									impPins = append(impPins, cPinMap)
								}

								for idx, p := range impPins {
									if pMap, ok := p.(map[string]any); ok {
										pMap["id"] = float64(idx + 1)
										impPins[idx] = pMap
									}
								}
								importDay["pins"] = impPins
							}

							cDays[i] = importDay
							break
						}
					}

					// importDay contains only the existing history of the user at this point
					existingHistory, _ := importDay["history"].([]any)
					history, err := appendHistory(existingHistory, importedHistory, currentEncKey)
					if err != nil {
						http.Error(w, "Error encrypting history, the import is incomplete", http.StatusInternalServerError)
						return
					}
					if len(history) > 0 {
						importDay["history"] = history
					}

					// If day does not exist yet, append as a new day record.
					if !foundDay {
						cDays = append(cDays, importDay)
					}
				}
				currentMonthData["days"] = cDays
				if err := utils.WriteMonth(userID, year, month, currentMonthData); err != nil {
					http.Error(w, "Error writing logs, the import is incomplete", http.StatusInternalServerError)
					return
				}
			}
		}
	}

	// 8. Process Templates
	var templatesFile *zip.File
	for _, f := range zipReader.File {
		if f.Name == "templates.json" {
			templatesFile = f
			break
		}
	}
	if templatesFile != nil {
		rc, _ := templatesFile.Open()
		var tmplData map[string]any
		json.NewDecoder(rc).Decode(&tmplData)
		rc.Close()

		if items, ok := tmplData["templates"].([]any); ok {
			currTmplData, _ := utils.GetTemplates(userID)
			if currTmplData["templates"] == nil {
				currTmplData["templates"] = []any{}
			}
			cItems := currTmplData["templates"].([]any)

			for _, item := range items {
				t := item.(map[string]any)
				name := getString(t, "name")
				text := getString(t, "text")

				if isEncrypted {
					name, _ = utils.DecryptText(name, importEncKey)
					text, _ = utils.DecryptText(text, importEncKey)
				}

				// Check duplicate
				dup := false
				for _, ci := range cItems {
					ct := ci.(map[string]any)
					cName, _ := utils.DecryptText(getString(ct, "name"), currentEncKey)
					if cName == name {
						dup = true
						break
					}
				}

				if !dup {
					isDefault := false
					if v, ok := t["is_default"].(bool); ok {
						isDefault = v
					}
					eName, _ := utils.EncryptText(name, currentEncKey)
					eText, _ := utils.EncryptText(text, currentEncKey)
					cItems = append(cItems, map[string]any{"name": eName, "text": eText, "is_default": isDefault})
				}
			}
			currTmplData["templates"] = cItems
			if err := utils.WriteTemplates(userID, currTmplData); err != nil {
				http.Error(w, "Error writing templates, the import is incomplete", http.StatusInternalServerError)
				return
			}
		}
	}

	// Success
	utils.JSONResponse(w, http.StatusOK, map[string]any{"success": true})
}
