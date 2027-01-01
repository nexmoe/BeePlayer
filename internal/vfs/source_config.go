package vfs

// SourceConfig holds editable configuration fields for adding or updating a source.
// Secret fields are passed through to the SourceBrowserProvider for secure storage.
type SourceConfig struct {
	Name       string `json:"name,omitempty"`
	Kind       SourceKind
	Market     string `json:"market,omitempty"`
	BrowseOnly bool   `json:"browseOnly,omitempty"`

	// Local folder
	LocalPath string `json:"localPath,omitempty"`

	// Cloudflare R2 / AWS S3 / MinIO
	Endpoint        string `json:"endpoint,omitempty"`
	Region          string `json:"region,omitempty"` // defaults to "auto" for Cloudflare R2 / S3
	Bucket          string `json:"bucket,omitempty"`
	Prefix          string `json:"prefix,omitempty"`
	ForcePathStyle  bool   `json:"forcePathStyle,omitempty"`
	AccessKeyID     string `json:",omitempty"`
	SecretAccessKey string `json:",omitempty"`
	SessionToken    string `json:",omitempty"`
	PublicBaseURL   string `json:"publicBaseURL,omitempty"`

	// SMB / NFS / SFTP / FTP
	Host           string `json:"host,omitempty"`
	Port           string `json:"port,omitempty"`
	Share          string `json:"share,omitempty"`
	ExportPath     string `json:"root,omitempty"`
	Username       string `json:",omitempty"`
	Password       string `json:",omitempty"`
	PrivateKeyPath string `json:",omitempty"`
	KnownHostsPath string `json:"knownHostsPath,omitempty"`
	Passphrase     string `json:",omitempty"`
	Guest          bool   `json:"guest,omitempty"`
	UseTLS         bool   `json:"useTLS,omitempty"`

	// WebDAV / Jellyfin / Emby / Plex
	URL    string `json:"url,omitempty"`
	APIKey string `json:",omitempty"`
	Token  string `json:",omitempty"`
	UserID string `json:"userID,omitempty"`

	// Plugin source
	ProviderKey  string            `json:"providerKey,omitempty"`
	PluginID     string            `json:"pluginId,omitempty"`
	PluginFields map[string]string `json:"pluginFields,omitempty"`
}

type SourceCredentials struct {
	Username, Password, APIKey, Token, AccessKeyID, SecretAccessKey, SessionToken, Passphrase string
	PrivateKey                                                                                []byte
}
