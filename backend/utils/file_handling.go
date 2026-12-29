package utils

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/google/uuid"
)

// Mutexes for file operations
var (
	UsersFileMutex    sync.RWMutex // For read-modify-write cycles on users.json (shared by all users)
	UserSettingsMutex sync.RWMutex // For user settings

	// usersIOMutex only guards a single read or write of users.json, so that nobody reads a
	// half-written file. It is private to GetUsers/WriteUsers and can be taken while
	// UsersFileMutex is held.
	usersIOMutex sync.RWMutex

	// userDataLocks holds one lock per user (int -> *sync.RWMutex)
	userDataLocks sync.Map
)

// UserDataLock returns the lock for the data of a single user (logs, files, tags and templates).
// All of it is stored in the user's own directory, so users never have to wait for each other.
// Take it only once per request (it is not reentrant) and after the request body has been read.
func UserDataLock(userID int) *sync.RWMutex {
	lock, _ := userDataLocks.LoadOrStore(userID, &sync.RWMutex{})
	return lock.(*sync.RWMutex)
}

// GetUsers retrieves the users from the users.json file
func GetUsers() (map[string]any, error) {
	usersIOMutex.RLock()
	defer usersIOMutex.RUnlock()

	// Try to open the users.json file
	filePath := filepath.Join(Settings.DataPath, "users.json")
	file, err := os.Open(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			Logger.Printf("users.json - File not found")
			return map[string]any{}, nil
		}
		Logger.Printf("Error opening users.json: %v", err)
		return nil, fmt.Errorf("internal server error when trying to open users.json")
	}
	defer file.Close()

	// Read the file content
	var content map[string]any
	decoder := json.NewDecoder(file)
	if err := decoder.Decode(&content); err != nil {
		if err == io.EOF {
			return map[string]any{}, nil
		}
		Logger.Printf("Error decoding users.json: %v", err)
		return nil, fmt.Errorf("internal server error when trying to decode users.json")
	}

	return content, nil
}

// WriteUsers writes the users to the users.json file
func WriteUsers(content map[string]any) error {
	usersIOMutex.Lock()
	defer usersIOMutex.Unlock()

	// Create the users.json file
	filePath := filepath.Join(Settings.DataPath, "users.json")
	file, err := os.Create(filePath)
	if err != nil {
		Logger.Printf("Error creating users.json: %v", err)
		return fmt.Errorf("internal server error when trying to create users.json")
	}
	defer file.Close()

	// Write the content to the file
	var encoder *json.Encoder
	if Settings.Indent > 0 {
		encoder = json.NewEncoder(file)
		encoder.SetIndent("", fmt.Sprintf("%*s", Settings.Indent, ""))
	} else {
		encoder = json.NewEncoder(file)
	}

	if err := encoder.Encode(content); err != nil {
		Logger.Printf("Error encoding users.json: %v", err)
		return fmt.Errorf("internal server error when trying to encode users.json")
	}

	return nil
}

// UserExists checks if a user with the given ID is (still) stored in users.json
func UserExists(userID int) (bool, error) {
	users, err := GetUsers()
	if err != nil {
		return false, err
	}

	usersList, _ := users["users"].([]any)
	for _, u := range usersList {
		user, ok := u.(map[string]any)
		if !ok {
			continue
		}
		if id, ok := user["user_id"].(float64); ok && int(id) == userID {
			return true, nil
		}
	}

	return false, nil
}

// GetMonth retrieves the logs for a specific month
func GetMonth(userID int, year, month int) (map[string]any, error) {
	// Try to open the month.json file
	filePath := filepath.Join(Settings.DataPath, fmt.Sprintf("%d/%d/%02d.json", userID, year, month))
	file, err := os.Open(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]any{}, nil
		}
		Logger.Printf("Error opening %s: %v", filePath, err)
		return nil, fmt.Errorf("internal server error when trying to open %d/%02d.json", year, month)
	}
	defer file.Close()

	// Read the file content
	var content map[string]any
	decoder := json.NewDecoder(file)
	if err := decoder.Decode(&content); err != nil {
		if err == io.EOF {
			return map[string]any{}, nil
		}
		Logger.Printf("Error decoding %s: %v", filePath, err)
		return nil, fmt.Errorf("internal server error when trying to decode %d/%02d.json", year, month)
	}

	return content, nil
}

// WriteMonth writes the logs for a specific month
func WriteMonth(userID int, year, month int, content map[string]any) error {
	// Create the directory if it doesn't exist
	dirPath := filepath.Join(Settings.DataPath, fmt.Sprintf("%d/%d", userID, year))
	if err := os.MkdirAll(dirPath, 0755); err != nil {
		Logger.Printf("Error creating directory %s: %v", dirPath, err)
		return fmt.Errorf("internal server error when trying to create directory %d/%d", userID, year)
	}

	// Create the month.json file
	filePath := filepath.Join(dirPath, fmt.Sprintf("%02d.json", month))
	file, err := os.Create(filePath)
	if err != nil {
		Logger.Printf("Error creating %s: %v", filePath, err)
		return fmt.Errorf("internal server error when trying to create %d/%02d.json", year, month)
	}
	defer file.Close()

	// Write the content to the file
	var encoder *json.Encoder
	if Settings.Indent > 0 {
		encoder = json.NewEncoder(file)
		encoder.SetIndent("", fmt.Sprintf("%*s", Settings.Indent, ""))
	} else {
		encoder = json.NewEncoder(file)
	}

	if err := encoder.Encode(content); err != nil {
		Logger.Printf("Error encoding %s: %v", filePath, err)
		return fmt.Errorf("internal server error when trying to encode %d/%02d.json", year, month)
	}

	return nil
}

// GetTags retrieves the tags for a specific user
func GetTags(userID int) (map[string]any, error) {
	// Try to open the tags.json file
	filePath := filepath.Join(Settings.DataPath, fmt.Sprintf("%d/tags.json", userID))
	file, err := os.Open(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]any{}, nil
		}
		Logger.Printf("Error opening %s: %v", filePath, err)
		return nil, fmt.Errorf("internal server error when trying to open tags.json")
	}
	defer file.Close()

	// Read the file content
	var content map[string]any
	decoder := json.NewDecoder(file)
	if err := decoder.Decode(&content); err != nil {
		if err == io.EOF {
			return map[string]any{}, nil
		}
		Logger.Printf("Error decoding %s: %v", filePath, err)
		return nil, fmt.Errorf("internal server error when trying to decode tags.json")
	}

	return content, nil
}

// WriteTags writes the tags for a specific user
func WriteTags(userID int, content map[string]any) error {
	// Create the directory if it doesn't exist
	dirPath := filepath.Join(Settings.DataPath, fmt.Sprintf("%d", userID))
	if err := os.MkdirAll(dirPath, 0755); err != nil {
		Logger.Printf("Error creating directory %s: %v", dirPath, err)
		return fmt.Errorf("internal server error when trying to create directory %d", userID)
	}

	// Create the tags.json file
	filePath := filepath.Join(dirPath, "tags.json")
	file, err := os.Create(filePath)
	if err != nil {
		Logger.Printf("Error creating %s: %v", filePath, err)
		return fmt.Errorf("internal server error when trying to create tags.json")
	}
	defer file.Close()

	// Write the content to the file
	var encoder *json.Encoder
	if Settings.Development && Settings.Indent > 0 {
		encoder = json.NewEncoder(file)
		encoder.SetIndent("", fmt.Sprintf("%*s", Settings.Indent, ""))
	} else {
		encoder = json.NewEncoder(file)
	}

	if err := encoder.Encode(content); err != nil {
		Logger.Printf("Error encoding %s: %v", filePath, err)
		return fmt.Errorf("internal server error when trying to encode tags.json")
	}

	return nil
}

// GetUserSettings retrieves the settings for a specific user
func GetUserSettings(userID int) (string, error) {
	// Try to open the settings.encrypted file
	filePath := filepath.Join(Settings.DataPath, fmt.Sprintf("%d/settings.encrypted", userID))
	file, err := os.Open(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		Logger.Printf("Error opening %s: %v", filePath, err)
		return "", fmt.Errorf("internal server error when trying to open settings.encrypted")
	}
	defer file.Close()

	// Read the file content
	content, err := io.ReadAll(file)
	if err != nil {
		Logger.Printf("Error reading %s: %v", filePath, err)
		return "", fmt.Errorf("internal server error when trying to read settings.encrypted")
	}

	return string(content), nil
}

// WriteUserSettings writes the settings for a specific user
func WriteUserSettings(userID int, content string) error {
	UserSettingsMutex.Lock()
	defer UserSettingsMutex.Unlock()

	// Create the directory if it doesn't exist
	dirPath := filepath.Join(Settings.DataPath, fmt.Sprintf("%d", userID))
	if err := os.MkdirAll(dirPath, 0755); err != nil {
		Logger.Printf("Error creating directory %s: %v", dirPath, err)
		return fmt.Errorf("internal server error when trying to create directory %d", userID)
	}

	// Create the settings.encrypted file
	filePath := filepath.Join(dirPath, "settings.encrypted")
	file, err := os.Create(filePath)
	if err != nil {
		Logger.Printf("Error creating %s: %v", filePath, err)
		return fmt.Errorf("internal server error when trying to create settings.encrypted")
	}
	defer file.Close()

	// Write the content to the file
	if _, err := file.WriteString(content); err != nil {
		Logger.Printf("Error writing %s: %v", filePath, err)
		return fmt.Errorf("internal server error when trying to write settings.encrypted")
	}

	return nil
}

// GetTemplates retrieves the templates for a specific user
func GetTemplates(userID int) (map[string]any, error) {
	// Try to open the templates.json file
	filePath := filepath.Join(Settings.DataPath, fmt.Sprintf("%d/templates.json", userID))
	file, err := os.Open(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			Logger.Printf("%s - File not found", filePath)
			return map[string]any{}, nil
		}
		Logger.Printf("Error opening %s: %v", filePath, err)
		return nil, fmt.Errorf("internal server error when trying to open templates.json")
	}
	defer file.Close()

	// Read the file content
	var content map[string]any
	decoder := json.NewDecoder(file)
	if err := decoder.Decode(&content); err != nil {
		if err == io.EOF {
			return map[string]any{}, nil
		}
		Logger.Printf("Error decoding %s: %v", filePath, err)
		return nil, fmt.Errorf("internal server error when trying to decode templates.json")
	}

	return content, nil
}

// WriteTemplates writes the templates for a specific user
func WriteTemplates(userID int, content map[string]any) error {
	// Create the directory if it doesn't exist
	dirPath := filepath.Join(Settings.DataPath, fmt.Sprintf("%d", userID))
	if err := os.MkdirAll(dirPath, 0755); err != nil {
		Logger.Printf("Error creating directory %s: %v", dirPath, err)
		return fmt.Errorf("internal server error when trying to create directory %d", userID)
	}

	// Create the templates.json file
	filePath := filepath.Join(dirPath, "templates.json")
	file, err := os.Create(filePath)
	if err != nil {
		Logger.Printf("Error creating %s: %v", filePath, err)
		return fmt.Errorf("internal server error when trying to create templates.json")
	}
	defer file.Close()

	// Write the content to the file
	var encoder *json.Encoder
	if Settings.Development && Settings.Indent > 0 {
		encoder = json.NewEncoder(file)
		encoder.SetIndent("", fmt.Sprintf("%*s", Settings.Indent, ""))
	} else {
		encoder = json.NewEncoder(file)
	}

	if err := encoder.Encode(content); err != nil {
		Logger.Printf("Error encoding %s: %v", filePath, err)
		return fmt.Errorf("internal server error when trying to encode templates.json")
	}

	return nil
}

// ErrInvalidFileID is returned when a file id is not a canonical UUID
var ErrInvalidFileID = errors.New("invalid file id")

// ValidateFileUUID ensures that a file id has one of the formats generated by DailyTxT.
// This prevents path traversal via user-controlled file ids ("../", absolute paths, etc.).
// Accepted formats:
//   - canonical UUID as generated by the frontend, e.g. "0193b6e2-7c1a-7d4e-9f3a-1b2c3d4e5f60"
//   - base64url-encoded (no padding) 16-byte UUID as generated by GenerateUUID, e.g. "JVsDBnHCZbqoAjSKUPLgGn"
func ValidateFileUUID(id string) error {
	// uuid.Parse also accepts "{...}", "urn:uuid:..." and hex without dashes -> require canonical form
	if parsed, err := uuid.Parse(id); err == nil && parsed.String() == id {
		return nil
	}

	if len(id) == base64.RawURLEncoding.EncodedLen(16) {
		if decoded, err := base64.RawURLEncoding.Strict().DecodeString(id); err == nil && len(decoded) == 16 {
			return nil
		}
	}

	return ErrInvalidFileID
}

// userFilesDir returns the directory holding the files of a user
func userFilesDir(userID int) string {
	return filepath.Join(Settings.DataPath, strconv.Itoa(userID), "files")
}

// openUserFilesRoot validates the file id and opens the user's files directory
// as an os.Root, which additionally guarantees that no access can escape it
// (including via symlinks).
func openUserFilesRoot(userID int, id string) (*os.Root, error) {
	if err := ValidateFileUUID(id); err != nil {
		Logger.Printf("Rejected invalid file id %q for user %d", id, userID)
		return nil, err
	}
	return os.OpenRoot(userFilesDir(userID))
}

// WriteFile writes a file for a specific user
func WriteFile(content []byte, userID int, id string) error {
	if err := ValidateFileUUID(id); err != nil {
		Logger.Printf("Rejected invalid file id %q for user %d", id, userID)
		return err
	}

	// Create the directory if it doesn't exist
	dirPath := userFilesDir(userID)
	if err := os.MkdirAll(dirPath, 0755); err != nil {
		Logger.Printf("Error creating directory %s: %v", dirPath, err)
		return fmt.Errorf("internal server error when trying to create directory %d/files", userID)
	}

	root, err := openUserFilesRoot(userID, id)
	if err != nil {
		Logger.Printf("Error opening directory %s: %v", dirPath, err)
		return fmt.Errorf("internal server error when trying to open directory %d/files", userID)
	}
	defer root.Close()

	// Create the file
	file, err := root.Create(id)
	if err != nil {
		Logger.Printf("Error creating %s/%s: %v", dirPath, id, err)
		return fmt.Errorf("internal server error when trying to create file %s", id)
	}
	defer file.Close()

	// Write the content to the file
	if _, err := file.Write(content); err != nil {
		Logger.Printf("Error writing %s/%s: %v", dirPath, id, err)
		return fmt.Errorf("internal server error when trying to write file %s", id)
	}

	return nil
}

// ReadFile reads a file for a specific user
func ReadFile(userID int, id string) ([]byte, error) {
	root, err := openUserFilesRoot(userID, id)
	if err != nil {
		if errors.Is(err, ErrInvalidFileID) {
			return nil, err
		}
		if os.IsNotExist(err) {
			Logger.Printf("%s - Directory not found", userFilesDir(userID))
			return nil, fmt.Errorf("file not found")
		}
		Logger.Printf("Error opening directory %s: %v", userFilesDir(userID), err)
		return nil, fmt.Errorf("internal server error when trying to open file %s", id)
	}
	defer root.Close()

	// Try to open the file
	file, err := root.Open(id)
	if err != nil {
		if os.IsNotExist(err) {
			Logger.Printf("%s/%s - File not found", userFilesDir(userID), id)
			return nil, fmt.Errorf("file not found")
		}
		Logger.Printf("Error opening %s/%s: %v", userFilesDir(userID), id, err)
		return nil, fmt.Errorf("internal server error when trying to open file %s", id)
	}
	defer file.Close()

	// Read the file content
	content, err := io.ReadAll(file)
	if err != nil {
		Logger.Printf("Error reading %s/%s: %v", userFilesDir(userID), id, err)
		return nil, fmt.Errorf("internal server error when trying to read file %s", id)
	}

	return content, nil
}

// RemoveFile removes a file for a specific user
func RemoveFile(userID int, id string) error {
	root, err := openUserFilesRoot(userID, id)
	if err != nil {
		if errors.Is(err, ErrInvalidFileID) {
			return err
		}
		Logger.Printf("Error opening directory %s: %v", userFilesDir(userID), err)
		return fmt.Errorf("internal server error when trying to remove file %s", id)
	}
	defer root.Close()

	// Try to remove the file
	if err := root.Remove(id); err != nil {
		Logger.Printf("Error removing %s/%s: %v", userFilesDir(userID), id, err)
		return fmt.Errorf("internal server error when trying to remove file %s", id)
	}

	return nil
}

// GetYears returns the years available for a specific user
func GetYears(userID int) ([]string, error) {
	// Try to read the user directory
	dirPath := filepath.Join(Settings.DataPath, fmt.Sprintf("%d", userID))
	entries, err := os.ReadDir(dirPath)
	if err != nil {
		if os.IsNotExist(err) {
			Logger.Printf("%s - Directory not found", dirPath)
			return []string{}, nil
		}
		Logger.Printf("Error reading directory %s: %v", dirPath, err)
		return nil, fmt.Errorf("internal server error when trying to read directory %d", userID)
	}

	// Filter years
	years := []string{}
	for _, entry := range entries {
		if entry.IsDir() && len(entry.Name()) == 4 {
			// Check if the name is a valid year (4 digits)
			if _, err := strconv.Atoi(entry.Name()); err == nil {
				years = append(years, entry.Name())
			}
		}
	}

	return years, nil
}

// GetMonths returns the months available for a specific user and year
func GetMonths(userID int, year string) ([]string, error) {
	// Try to read the year directory
	dirPath := filepath.Join(Settings.DataPath, fmt.Sprintf("%d/%s", userID, year))
	entries, err := os.ReadDir(dirPath)
	if err != nil {
		if os.IsNotExist(err) {
			Logger.Printf("%s - Directory not found", dirPath)
			return []string{}, nil
		}
		Logger.Printf("Error reading directory %s: %v", dirPath, err)
		return nil, fmt.Errorf("internal server error when trying to read directory %d/%s", userID, year)
	}

	// Filter months
	months := []string{}
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".json") {
			// Extract month from filename (remove .json)
			month := strings.TrimSuffix(entry.Name(), ".json")
			months = append(months, month)
		}
	}

	return months, nil
}

func DeleteUserData(userID int) error {
	// Try to remove the user directory
	dirPath := filepath.Join(Settings.DataPath, strconv.Itoa(userID))
	if err := os.RemoveAll(dirPath); err != nil {
		Logger.Printf("Error removing directory %s: %v", dirPath, err)
		return fmt.Errorf("internal server error when trying to remove user data for ID %d", userID)
	}

	return nil
}

// saves the hash, salt and encrypted derived key of the backup codes to the users.json file
func SaveBackupCodes(userID int, codes []map[string]any) error {
	UsersFileMutex.Lock()
	defer UsersFileMutex.Unlock()

	// Get the current users
	users, err := GetUsers()
	if err != nil {
		return fmt.Errorf("error getting users: %v", err)
	}

	// Find the user with the given ID in the users array
	usersList, ok := users["users"].([]any)
	if !ok {
		return fmt.Errorf("invalid users format, 'users' is not an array")
	}

	var foundUser map[string]any
	for _, u := range usersList {
		uMap, ok := u.(map[string]any)
		if !ok {
			continue
		}
		if id, ok := uMap["user_id"].(float64); ok && int(id) == userID {
			foundUser = uMap
			break
		}
	}

	if foundUser == nil {
		return fmt.Errorf("user with ID %d does not exist", userID)
	}

	// Save the backup codes to the user's data
	foundUser["backup_codes"] = codes

	// Write the updated users back to the file
	if err := WriteUsers(users); err != nil {
		return fmt.Errorf("error writing users: %v", err)
	}

	return nil
}

func GetChangelog() (map[string]any, error) {
	// Try to open the changelog.json file
	filePath := "changelog.json"
	file, err := os.Open(filePath)
	if err != nil {
		Logger.Printf("Error opening %s: %v", filePath, err)
		return nil, fmt.Errorf("internal server error when trying to open changelog.json")
	}
	defer file.Close()

	// Read the file content
	var content map[string]any
	decoder := json.NewDecoder(file)
	if err := decoder.Decode(&content); err != nil {
		if err == io.EOF {
			return map[string]any{}, nil
		}
		Logger.Printf("Error decoding %s: %v", filePath, err)
		return nil, fmt.Errorf("internal server error when trying to decode changelog.json")
	}

	return content, nil
}
