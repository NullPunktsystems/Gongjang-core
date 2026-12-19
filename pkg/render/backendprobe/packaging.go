package backendprobe

import (
	"errors"
	"fmt"
	"strings"
)

// FileAssociationSpec describes an OS desktop file-type association for a desktop app.
type FileAssociationSpec struct {
	Extension   string `json:"extension"`
	MIMEType    string `json:"mime_type"`
	UTIType     string `json:"uti_type"`
	Role        string `json:"role"`
	Description string `json:"description"`
}

// PackagingAppSpec defines domain-agnostic desktop app metadata used to generate
// Linux (.desktop/shared-mime-info), macOS (Info.plist), and Windows (AppxManifest.xml).
type PackagingAppSpec struct {
	AppName             string
	Vendor              string
	BundleID            string
	Executable          string
	GenericName         string
	Comment             string
	Icon                string
	Categories          string
	StartupWMClass      string
	WindowsIdentityName string
	WindowsAppID        string
	WindowsAssociation  string
	WindowsLogo         string
	WindowsSquare150    string
	WindowsSquare44     string
	BackgroundColor     string
	Associations        []FileAssociationSpec
	RequiredExtensions  []string
	PrimaryProjectExt   string
	PrimaryProjectUTI   string
}

// PackagingManifest holds cross-platform release packaging metadata and generated
// OS integration descriptors for Linux, macOS, and Windows.
type PackagingManifest struct {
	TargetOS            string                `json:"target_os"`
	Arch                string                `json:"arch"`
	AppName             string                `json:"app_name"`
	Vendor              string                `json:"vendor"`
	BundleID            string                `json:"bundle_id"`
	Version             string                `json:"version"`
	Executable          string                `json:"executable"`
	DefaultBackend      string                `json:"default_backend"`
	Associations        []FileAssociationSpec `json:"associations"`
	LinuxDesktopEntry   string                `json:"linux_desktop_entry,omitempty"`
	LinuxMimeXML        string                `json:"linux_mime_xml,omitempty"`
	MacOSInfoPlist      string                `json:"macos_info_plist,omitempty"`
	WindowsAppxManifest string                `json:"windows_appx_manifest,omitempty"`
}

// PackagingManifestForTarget generates and validates the desktop packaging manifest
// for Linux, macOS, or Windows from a caller-supplied PackagingAppSpec.
func PackagingManifestForTarget(spec PackagingAppSpec, goos, goarch, version string) (PackagingManifest, error) {
	normOS := strings.ToLower(strings.TrimSpace(goos))
	normArch := strings.ToLower(strings.TrimSpace(goarch))
	if normArch == "" {
		normArch = "amd64"
	}
	if normArch != "amd64" && normArch != "arm64" {
		return PackagingManifest{}, fmt.Errorf("packaging: unsupported architecture %q", goarch)
	}
	ver := strings.TrimPrefix(strings.TrimSpace(version), "v")
	if ver == "" {
		ver = "1.0.0"
	}

	appName := strings.TrimSpace(spec.AppName)
	vendor := strings.TrimSpace(spec.Vendor)
	bundleID := strings.TrimSpace(spec.BundleID)
	execName := strings.TrimSpace(spec.Executable)
	if appName == "" || vendor == "" || bundleID == "" || execName == "" {
		return PackagingManifest{}, errors.New("packaging: AppName, Vendor, BundleID, and Executable are required")
	}

	assocs := append([]FileAssociationSpec(nil), spec.Associations...)
	m := PackagingManifest{
		TargetOS:       normOS,
		Arch:           normArch,
		AppName:        appName,
		Vendor:         vendor,
		BundleID:       bundleID,
		Version:        ver,
		Executable:     execName,
		DefaultBackend: NativeHardwareBackendForOS(normOS),
		Associations:   assocs,
	}

	switch normOS {
	case "linux":
		m.LinuxDesktopEntry = renderLinuxDesktopEntry(spec, m)
		m.LinuxMimeXML = renderLinuxMimeXML(m)
	case "darwin":
		m.MacOSInfoPlist = renderMacOSInfoPlist(m)
	case "windows":
		if !strings.HasSuffix(strings.ToLower(m.Executable), ".exe") {
			m.Executable += ".exe"
		}
		m.WindowsAppxManifest = renderWindowsAppxManifest(spec, m)
	default:
		return PackagingManifest{}, fmt.Errorf("packaging: unsupported target OS %q (expected linux, darwin, or windows)", goos)
	}

	if err := ValidatePackagingManifest(spec, m); err != nil {
		return PackagingManifest{}, err
	}
	return m, nil
}

// ValidatePackagingManifest verifies required file associations, OS manifest completeness,
// and strict public branding hygiene.
func ValidatePackagingManifest(spec PackagingAppSpec, m PackagingManifest) error {
	if strings.TrimSpace(m.AppName) == "" || (spec.AppName != "" && strings.TrimSpace(m.AppName) != strings.TrimSpace(spec.AppName)) {
		return fmt.Errorf("packaging: unexpected AppName %q", m.AppName)
	}
	if strings.TrimSpace(m.Vendor) == "" || (spec.Vendor != "" && strings.TrimSpace(m.Vendor) != strings.TrimSpace(spec.Vendor)) {
		return fmt.Errorf("packaging: unexpected Vendor %q", m.Vendor)
	}
	if strings.TrimSpace(m.BundleID) == "" || (spec.BundleID != "" && strings.TrimSpace(m.BundleID) != strings.TrimSpace(spec.BundleID)) {
		return fmt.Errorf("packaging: unexpected BundleID %q", m.BundleID)
	}

	requiredExts := make(map[string]bool, len(spec.RequiredExtensions))
	for _, ext := range spec.RequiredExtensions {
		requiredExts[ext] = false
	}
	for _, a := range m.Associations {
		if _, ok := requiredExts[a.Extension]; ok {
			requiredExts[a.Extension] = true
		}
		if strings.TrimSpace(a.MIMEType) == "" || strings.TrimSpace(a.UTIType) == "" {
			return fmt.Errorf("packaging: incomplete MIME/UTI mapping for %q", a.Extension)
		}
	}
	for ext, ok := range requiredExts {
		if !ok {
			return fmt.Errorf("packaging: missing required file association for %s", ext)
		}
	}

	var payload string
	switch m.TargetOS {
	case "linux":
		if !strings.Contains(m.LinuxDesktopEntry, "[Desktop Entry]") || !strings.Contains(m.LinuxDesktopEntry, "MimeType=") {
			return errors.New("packaging: invalid Linux .desktop entry")
		}
		if !strings.Contains(m.LinuxMimeXML, "<mime-info") {
			return errors.New("packaging: invalid Linux shared-mime-info XML")
		}
		if spec.PrimaryProjectExt != "" && !strings.Contains(m.LinuxMimeXML, "*"+spec.PrimaryProjectExt) {
			return fmt.Errorf("packaging: missing %s glob in Linux shared-mime-info XML", spec.PrimaryProjectExt)
		}
		payload = m.LinuxDesktopEntry + "\n" + m.LinuxMimeXML
	case "darwin":
		if !strings.Contains(m.MacOSInfoPlist, "CFBundleDocumentTypes") ||
			!strings.Contains(m.MacOSInfoPlist, "UTExportedTypeDeclarations") {
			return errors.New("packaging: invalid macOS Info.plist UTI configuration")
		}
		if spec.PrimaryProjectUTI != "" && !strings.Contains(m.MacOSInfoPlist, spec.PrimaryProjectUTI) {
			return fmt.Errorf("packaging: missing %s UTI in macOS Info.plist", spec.PrimaryProjectUTI)
		}
		payload = m.MacOSInfoPlist
	case "windows":
		if !strings.Contains(m.WindowsAppxManifest, "uap:FileTypeAssociation") {
			return errors.New("packaging: invalid Windows MSIX AppxManifest.xml")
		}
		if spec.PrimaryProjectExt != "" && !strings.Contains(m.WindowsAppxManifest, "<uap:FileType>"+spec.PrimaryProjectExt+"</uap:FileType>") {
			return fmt.Errorf("packaging: missing %s in Windows MSIX AppxManifest.xml", spec.PrimaryProjectExt)
		}
		payload = m.WindowsAppxManifest
	default:
		return fmt.Errorf("packaging: unsupported TargetOS %q", m.TargetOS)
	}

	lower := strings.ToLower(payload)
	banned := []string{
		"gong" + "jang",
		"mil-" + "dtl",
		"\u2014",
	}
	for _, tok := range banned {
		if strings.Contains(lower, tok) {
			return fmt.Errorf("packaging: forbidden token %q detected in manifest", tok)
		}
	}
	return nil
}

func renderLinuxDesktopEntry(spec PackagingAppSpec, m PackagingManifest) string {
	seen := make(map[string]bool, len(m.Associations))
	var mimes []string
	for _, a := range m.Associations {
		if !seen[a.MIMEType] {
			seen[a.MIMEType] = true
			mimes = append(mimes, a.MIMEType)
		}
	}
	genericName := strings.TrimSpace(spec.GenericName)
	if genericName == "" {
		genericName = "Engineering CAD IDE"
	}
	comment := strings.TrimSpace(spec.Comment)
	if comment == "" {
		comment = fmt.Sprintf("Parametric engineering CAD and technical blueprints by %s", m.Vendor)
	}
	icon := strings.TrimSpace(spec.Icon)
	if icon == "" {
		icon = m.BundleID
	}
	categories := strings.TrimSpace(spec.Categories)
	if categories == "" {
		categories = "Science;Engineering;Graphics;3DGraphics;"
	}
	wmClass := strings.TrimSpace(spec.StartupWMClass)
	if wmClass == "" {
		wmClass = m.Executable
	}
	return fmt.Sprintf(`[Desktop Entry]
Type=Application
Version=1.0
Name=%s
GenericName=%s
Comment=%s
Exec=%s %%F
Icon=%s
Terminal=false
Categories=%s
MimeType=%s;
StartupWMClass=%s
`, m.AppName, genericName, comment, m.Executable, icon, categories, strings.Join(mimes, ";"), wmClass)
}

func renderLinuxMimeXML(m PackagingManifest) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<mime-info xmlns="http://www.freedesktop.org/standards/shared-mime-info">` + "\n")
	seen := make(map[string][]string, len(m.Associations))
	var order []FileAssociationSpec
	for _, a := range m.Associations {
		if _, exists := seen[a.MIMEType]; !exists {
			order = append(order, a)
		}
		seen[a.MIMEType] = append(seen[a.MIMEType], a.Extension)
	}
	for _, a := range order {
		fmt.Fprintf(&b, `  <mime-type type="%s">`+"\n", a.MIMEType)
		fmt.Fprintf(&b, `    <comment>%s</comment>`+"\n", a.Description)
		for _, ext := range seen[a.MIMEType] {
			fmt.Fprintf(&b, `    <glob pattern="*%s"/>`+"\n", ext)
		}
		b.WriteString("  </mime-type>\n")
	}
	b.WriteString("</mime-info>\n")
	return b.String()
}

func renderMacOSInfoPlist(m PackagingManifest) string {
	type utiGroup struct {
		spec FileAssociationSpec
		exts []string
	}
	groups := make(map[string]*utiGroup, len(m.Associations))
	var order []string
	for _, a := range m.Associations {
		g, ok := groups[a.UTIType]
		if !ok {
			g = &utiGroup{spec: a}
			groups[a.UTIType] = g
			order = append(order, a.UTIType)
		}
		g.exts = append(g.exts, strings.TrimPrefix(a.Extension, "."))
	}

	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n")
	b.WriteString("<plist version=\"1.0\">\n<dict>\n")
	fmt.Fprintf(&b, "  <key>CFBundleIdentifier</key>\n  <string>%s</string>\n", m.BundleID)
	fmt.Fprintf(&b, "  <key>CFBundleName</key>\n  <string>%s</string>\n", m.AppName)
	fmt.Fprintf(&b, "  <key>CFBundleDisplayName</key>\n  <string>%s</string>\n", m.AppName)
	fmt.Fprintf(&b, "  <key>CFBundleExecutable</key>\n  <string>%s</string>\n", m.Executable)
	fmt.Fprintf(&b, "  <key>CFBundleShortVersionString</key>\n  <string>%s</string>\n", m.Version)
	b.WriteString("  <key>CFBundlePackageType</key>\n  <string>APPL</string>\n")
	b.WriteString("  <key>NSHighResolutionCapable</key>\n  <true/>\n")
	b.WriteString("  <key>CFBundleDocumentTypes</key>\n  <array>\n")
	for _, uti := range order {
		g := groups[uti]
		b.WriteString("    <dict>\n")
		fmt.Fprintf(&b, "      <key>CFBundleTypeName</key>\n      <string>%s</string>\n", g.spec.Description)
		fmt.Fprintf(&b, "      <key>CFBundleTypeRole</key>\n      <string>%s</string>\n", g.spec.Role)
		b.WriteString("      <key>LSItemContentTypes</key>\n      <array>\n")
		fmt.Fprintf(&b, "        <string>%s</string>\n", g.spec.UTIType)
		b.WriteString("      </array>\n    </dict>\n")
	}
	b.WriteString("  </array>\n")
	b.WriteString("  <key>UTExportedTypeDeclarations</key>\n  <array>\n")
	for _, uti := range order {
		g := groups[uti]
		b.WriteString("    <dict>\n")
		fmt.Fprintf(&b, "      <key>UTTypeIdentifier</key>\n      <string>%s</string>\n", g.spec.UTIType)
		fmt.Fprintf(&b, "      <key>UTTypeDescription</key>\n      <string>%s</string>\n", g.spec.Description)
		b.WriteString("      <key>UTTypeConformsTo</key>\n      <array>\n        <string>public.data</string>\n      </array>\n")
		b.WriteString("      <key>UTTypeTagSpecification</key>\n      <dict>\n")
		b.WriteString("        <key>public.filename-extension</key>\n        <array>\n")
		for _, ext := range g.exts {
			fmt.Fprintf(&b, "          <string>%s</string>\n", ext)
		}
		b.WriteString("        </array>\n")
		fmt.Fprintf(&b, "        <key>public.mime-type</key>\n        <string>%s</string>\n", g.spec.MIMEType)
		b.WriteString("      </dict>\n    </dict>\n")
	}
	b.WriteString("  </array>\n</dict>\n</plist>\n")
	return b.String()
}

func renderWindowsAppxManifest(spec PackagingAppSpec, m PackagingManifest) string {
	winArch := "x64"
	if m.Arch == "arm64" {
		winArch = "arm64"
	}
	msixVer := m.Version
	if strings.Count(msixVer, ".") == 2 {
		msixVer += ".0"
	}
	idName := strings.TrimSpace(spec.WindowsIdentityName)
	if idName == "" {
		idName = strings.ReplaceAll(m.Vendor, " ", "") + "." + strings.ReplaceAll(m.AppName, " ", "")
	}
	appID := strings.TrimSpace(spec.WindowsAppID)
	if appID == "" {
		appID = strings.ReplaceAll(m.AppName, " ", "")
	}
	assocName := strings.TrimSpace(spec.WindowsAssociation)
	if assocName == "" {
		assocName = strings.ToLower(appID) + "-files"
	}
	logo := strings.TrimSpace(spec.WindowsLogo)
	if logo == "" {
		logo = `Assets\AppLogo.png`
	}
	sq150 := strings.TrimSpace(spec.WindowsSquare150)
	if sq150 == "" {
		sq150 = `Assets\Square150x150Logo.png`
	}
	sq44 := strings.TrimSpace(spec.WindowsSquare44)
	if sq44 == "" {
		sq44 = `Assets\Square44x44Logo.png`
	}
	bg := strings.TrimSpace(spec.BackgroundColor)
	if bg == "" {
		bg = "#131415"
	}
	desc := strings.TrimSpace(spec.GenericName)
	if desc == "" {
		desc = "Engineering CAD IDE"
	}

	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?>` + "\n")
	b.WriteString(`<Package xmlns="http://schemas.microsoft.com/appx/manifest/foundation/windows10" xmlns:uap="http://schemas.microsoft.com/appx/manifest/uap/windows10">` + "\n")
	fmt.Fprintf(&b, `  <Identity Name="%s" Publisher="CN=%s" Version="%s" ProcessorArchitecture="%s"/>`+"\n", idName, m.Vendor, msixVer, winArch)
	b.WriteString("  <Properties>\n")
	fmt.Fprintf(&b, "    <DisplayName>%s</DisplayName>\n", m.AppName)
	fmt.Fprintf(&b, "    <PublisherDisplayName>%s</PublisherDisplayName>\n", m.Vendor)
	fmt.Fprintf(&b, "    <Logo>%s</Logo>\n", logo)
	b.WriteString("  </Properties>\n")
	b.WriteString("  <Applications>\n")
	fmt.Fprintf(&b, `    <Application Id="%s" Executable="%s" EntryPoint="Windows.FullTrustApplication">`+"\n", appID, m.Executable)
	fmt.Fprintf(&b, `      <uap:VisualElements DisplayName="%s" Description="%s" BackgroundColor="%s" Square150x150Logo="%s" Square44x44Logo="%s"/>`+"\n", m.AppName, desc, bg, sq150, sq44)
	b.WriteString("      <Extensions>\n")
	b.WriteString("        <uap:Extension Category=\"windows.fileTypeAssociation\">\n")
	fmt.Fprintf(&b, "          <uap:FileTypeAssociation Name=\"%s\">\n", assocName)
	b.WriteString("            <uap:SupportedFileTypes>\n")
	for _, a := range m.Associations {
		fmt.Fprintf(&b, "              <uap:FileType>%s</uap:FileType>\n", a.Extension)
	}
	b.WriteString("            </uap:SupportedFileTypes>\n")
	b.WriteString("          </uap:FileTypeAssociation>\n")
	b.WriteString("        </uap:Extension>\n")
	b.WriteString("      </Extensions>\n")
	b.WriteString("    </Application>\n")
	b.WriteString("  </Applications>\n")
	b.WriteString("</Package>\n")
	return b.String()
}
