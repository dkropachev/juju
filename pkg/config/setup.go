package config

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"

	"golang.org/x/term"
)

var openBrowserFunc = openBrowserURL
var copyToClipboardFunc = copyTextToClipboard

type selectorOption struct {
	Label string
}

// Setup runs the interactive first-time setup flow, matching juju's behavior.
// Returns the selected provider ID and model ID.
func Setup(reader *bufio.Reader) (providerID, modelID string, err error) {
	providerID, err = SelectProvider(reader)
	if err != nil {
		return "", "", err
	}

	// Check if we have an API key for this provider
	apiKey := ResolveAPIKey(providerID)
	if apiKey == "" {
		cred, credErr := PromptProviderCredential(reader, os.Stdout, providerID)
		if credErr != nil {
			return "", "", credErr
		}
		cred.ID = providerID
		cred.ProviderID = providerID
		if saveErr := UpsertCredential(*cred); saveErr != nil {
			fmt.Fprintf(os.Stderr, "Warning: could not save credentials: %v\n", saveErr)
		}
		apiKey = cred.APIKey
		if apiKey == "" {
			apiKey, err = PromptAPIKey(reader, providerID)
			if err != nil {
				return "", "", err
			}
		}
		fmt.Printf("\n\033[32m%s configured successfully!\033[0m\n", providerID)
	}

	// Select model
	modelID, err = SelectModel(reader, providerID)
	if err != nil {
		return "", "", err
	}

	// Save config
	cfg := &Config{}
	cfg.UpsertAccount(providerID, providerID, ResolveBaseURL(providerID))
	cfg.SetPurposeBinding(PurposeChatDefault, providerID, modelID)
	if err := SaveConfig(cfg); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: could not save config: %v\n", err)
	}

	return providerID, modelID, nil
}

// SelectProvider shows the interactive provider selection menu.
func SelectProvider(reader *bufio.Reader) (string, error) {
	statuses := GetAllProviderStatus()

	options := make([]selectorOption, 0, len(statuses))
	for _, s := range statuses {
		loggedIn := "✗"
		if s.LoggedIn {
			loggedIn = "✓"
		}
		host := extractHost(s.Provider.BaseURL)
		options = append(options, selectorOption{
			Label: fmt.Sprintf("%-22s  %-35s  %s", s.Provider.Name, host, loggedIn),
		})
	}
	if idx, err := runTTYSelector("Provider", options); err == nil {
		selected := statuses[idx].Provider.ID
		fmt.Printf("\n\033[32m%s is now the default provider\033[0m\n", selected)
		return selected, nil
	}

	// Print header
	fmt.Println()
	fmt.Printf("  \033[1m%-4s  %-22s  %-35s  %-8s\033[0m\n", "#", "NAME", "HOST", "LOGGED IN")
	fmt.Printf("  %-4s  %-22s  %-35s  %-8s\n", "─", "────", "────", "─────────")

	for i, s := range statuses {
		loggedIn := "\033[31m✗\033[0m"
		if s.LoggedIn {
			loggedIn = "\033[32m✓\033[0m"
		}
		host := extractHost(s.Provider.BaseURL)
		fmt.Printf("  \033[36m%-4d\033[0m  %-22s  %-35s  %s\n",
			i+1, s.Provider.Name, host, loggedIn)
	}

	fmt.Printf("\n\033[33mProvider\033[0m [enter number]: ")

	input, err := reader.ReadString('\n')
	if err != nil {
		return "", fmt.Errorf("failed to read input: %w", err)
	}

	input = strings.TrimSpace(input)
	num, err := strconv.Atoi(input)
	if err != nil || num < 1 || num > len(statuses) {
		return "", fmt.Errorf("invalid selection: %s", input)
	}

	selected := statuses[num-1].Provider.ID
	fmt.Printf("\n\033[32m%s is now the default provider\033[0m\n", selected)
	return selected, nil
}

// PromptAPIKey prompts the user to enter an API key for a provider.
func PromptAPIKey(reader *bufio.Reader, providerID string) (string, error) {
	prov := FindProviderByID(providerID)
	envVar := "API_KEY"
	if prov != nil {
		envVar = prov.APIKeyEnvVar
	}

	fmt.Printf("\n\033[33mEnter your %s API key\033[0m (env: %s): ", providerID, envVar)

	input, err := reader.ReadString('\n')
	if err != nil {
		return "", fmt.Errorf("failed to read input: %w", err)
	}

	key := strings.TrimSpace(input)
	if key == "" {
		return "", fmt.Errorf("API key cannot be empty")
	}

	return key, nil
}

func PromptProviderCredential(reader *bufio.Reader, out io.Writer, providerID string) (*Credential, error) {
	if providerID == "github_copilot" {
		return PromptGitHubCopilotCredential(reader, out)
	}
	key, err := PromptAPIKey(reader, providerID)
	if err != nil {
		return nil, err
	}
	return &Credential{ID: providerID, APIKey: key}, nil
}

func PromptGitHubCopilotCredential(reader *bufio.Reader, out io.Writer) (*Credential, error) {
	type option struct {
		label string
		kind  string
	}

	options := make([]option, 0, 3)
	if HasLegacyGitHubCopilotCredential() {
		options = append(options, option{label: "Import existing GitHub Copilot login (Recommended)", kind: "import"})
	}
	options = append(options,
		option{label: "Sign in with GitHub device flow", kind: "device"},
		option{label: "Paste Copilot token manually", kind: "manual"},
	)

	fmt.Fprintln(out)
	fmt.Fprintln(out, "\033[1mGitHub Copilot Authentication\033[0m")
	for i, opt := range options {
		fmt.Fprintf(out, "  \033[36m%d.\033[0m %s\n", i+1, opt.label)
	}
	fmt.Fprint(out, "\n\033[33mAuth method\033[0m [enter number]: ")
	input, err := reader.ReadString('\n')
	if err != nil {
		return nil, fmt.Errorf("failed to read input: %w", err)
	}
	input = strings.TrimSpace(input)
	num, err := strconv.Atoi(input)
	if err != nil || num < 1 || num > len(options) {
		return nil, fmt.Errorf("invalid selection: %s", input)
	}

	switch options[num-1].kind {
	case "import":
		cred, err := ImportLegacyGitHubCopilotCredential()
		if err != nil {
			return nil, err
		}
		fmt.Fprintln(out, "\n\033[32mImported existing GitHub Copilot login.\033[0m")
		return cred, nil
	case "device":
		return AuthenticateGitHubCopilotWithDeviceFlow(out)
	case "manual":
		key, err := PromptAPIKey(reader, "github_copilot")
		if err != nil {
			return nil, err
		}
		return &Credential{
			ID:            "github_copilot",
			APIKey:        key,
			CustomHeaders: defaultCopilotOAuthConfig.CustomHeaders,
		}, nil
	default:
		return nil, fmt.Errorf("unsupported auth method")
	}
}

func AuthenticateGitHubCopilotWithDeviceFlow(out io.Writer) (*Credential, error) {
	device, err := StartGitHubCopilotDeviceFlow()
	if err != nil {
		return nil, err
	}

	fmt.Fprintln(out)
	fmt.Fprintln(out, "\033[1mSign in to GitHub Copilot\033[0m")
	fmt.Fprintf(out, "  1. Open: \033[36m%s\033[0m\n", device.VerificationURI)
	fmt.Fprintf(out, "  2. Enter code: \033[1m%s\033[0m\n", device.UserCode)
	fmt.Fprintln(out, "  3. Approve access in your browser")
	if err := copyToClipboardFunc(device.UserCode); err == nil {
		fmt.Fprintln(out, "     Device code copied to clipboard")
	} else {
		fmt.Fprintln(out, "     Copy the device code manually if clipboard access is unavailable")
	}
	if err := openBrowserFunc(device.VerificationURI); err == nil {
		fmt.Fprintln(out, "  4. Browser opened automatically")
	} else {
		fmt.Fprintln(out, "  4. Open the URL manually if your browser did not launch")
	}
	fmt.Fprintln(out, "\nWaiting for GitHub authorization...")

	accessToken, err := PollGitHubCopilotAccessToken(device.DeviceCode, device.Interval)
	if err != nil {
		return nil, err
	}

	cred, err := BuildGitHubCopilotCredentialFromAccessToken(accessToken)
	if err != nil {
		return nil, err
	}
	fmt.Fprintln(out, "\033[32mGitHub Copilot authentication completed.\033[0m")
	return cred, nil
}

func openBrowserURL(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		if _, err := exec.LookPath("xdg-open"); err == nil {
			cmd = exec.Command("xdg-open", url)
		} else if _, err := exec.LookPath("gio"); err == nil {
			cmd = exec.Command("gio", "open", url)
		} else {
			return fmt.Errorf("no browser opener available")
		}
	}
	return cmd.Start()
}

func copyTextToClipboard(text string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("pbcopy")
	case "windows":
		cmd = exec.Command("cmd", "/c", "clip")
	default:
		if _, err := exec.LookPath("wl-copy"); err == nil {
			cmd = exec.Command("wl-copy")
		} else if _, err := exec.LookPath("xclip"); err == nil {
			cmd = exec.Command("xclip", "-selection", "clipboard")
		} else if _, err := exec.LookPath("xsel"); err == nil {
			cmd = exec.Command("xsel", "--clipboard", "--input")
		} else {
			return fmt.Errorf("no clipboard command available")
		}
	}
	cmd.Stdin = strings.NewReader(text)
	return cmd.Run()
}

// SelectModel shows the interactive model selection menu.
func SelectModel(reader *bufio.Reader, providerID string) (string, error) {
	return SelectModelWithAuth(reader, providerID, ResolveAPIKey(providerID), ResolveCustomHeaders(providerID))
}

// SelectModelWithAuth shows the interactive model selection menu using the provided auth context.
func SelectModelWithAuth(reader *bufio.Reader, providerID, apiKey string, headers map[string]string) (string, error) {
	models, err := LoadModelsForProviderWithAuth(providerID, apiKey, headers)
	if err != nil {
		return "", fmt.Errorf("failed to load models for provider %s: %w", providerID, err)
	}

	if len(models) == 0 {
		// No hardcoded models - prompt for model ID directly
		fmt.Printf("\n\033[33mModel ID\033[0m: ")
		input, err := reader.ReadString('\n')
		if err != nil {
			return "", fmt.Errorf("failed to read input: %w", err)
		}
		model := strings.TrimSpace(input)
		if model == "" {
			return "", fmt.Errorf("model ID cannot be empty")
		}
		fmt.Printf("\n\033[32mSwitched to model: %s\033[0m\n", model)
		return model, nil
	}

	options := make([]selectorOption, 0, len(models))
	for _, m := range models {
		options = append(options, selectorOption{
			Label: fmt.Sprintf("%-30s  %-15s  %-10s", m.Name, providerID, FormatContextLength(m.ContextLength)),
		})
	}
	if idx, err := runTTYSelector("Model", options); err == nil {
		selected := models[idx].ID
		fmt.Printf("\n\033[32mSwitched to model: %s\033[0m\n", selected)
		return selected, nil
	}

	// Print model table
	fmt.Println()
	fmt.Printf("  \033[1m%-4s  %-30s  %-15s  %-10s\033[0m\n", "#", "MODEL", "PROVIDER", "CONTEXT")
	fmt.Printf("  %-4s  %-30s  %-15s  %-10s\n", "─", "─────", "────────", "───────")

	for i, m := range models {
		ctx := FormatContextLength(m.ContextLength)
		tools := ""
		if m.ToolSupported {
			tools = "✓"
		}
		_ = tools
		fmt.Printf("  \033[36m%-4d\033[0m  %-30s  %-15s  %-10s\n",
			i+1, m.Name, providerID, ctx)
	}

	fmt.Printf("\n\033[33mModel\033[0m [enter number]: ")

	input, err := reader.ReadString('\n')
	if err != nil {
		return "", fmt.Errorf("failed to read input: %w", err)
	}

	input = strings.TrimSpace(input)
	num, err := strconv.Atoi(input)
	if err != nil || num < 1 || num > len(models) {
		return "", fmt.Errorf("invalid selection: %s", input)
	}

	selected := models[num-1].ID
	fmt.Printf("\n\033[32mSwitched to model: %s\033[0m\n", selected)
	return selected, nil
}

func runTTYSelector(title string, options []selectorOption) (int, error) {
	if len(options) == 0 {
		return 0, fmt.Errorf("no options")
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		return 0, fmt.Errorf("interactive selector unavailable")
	}

	oldState, err := term.MakeRaw(int(os.Stdin.Fd()))
	if err != nil {
		return 0, err
	}
	defer term.Restore(int(os.Stdin.Fd()), oldState)
	fmt.Print("\033[?25l")
	defer fmt.Print("\033[?25h")

	idx, err := runInteractiveSelector(os.Stdin, os.Stdout, title, options, 0)
	fmt.Print("\r\n")
	return idx, err
}

func runInteractiveSelector(in io.Reader, out io.Writer, title string, options []selectorOption, selected int) (int, error) {
	reader := bufio.NewReader(in)
	renderedLines := 0

	for {
		renderedLines = renderSelector(out, title, options, selected, renderedLines)

		b, err := reader.ReadByte()
		if err != nil {
			return 0, fmt.Errorf("failed to read selection: %w", err)
		}

		switch b {
		case '\r', '\n':
			return selected, nil
		case 3:
			return 0, fmt.Errorf("selection cancelled")
		case 'k', 'K':
			selected--
		case 'j', 'J':
			selected++
		case 27:
			next, err := reader.ReadByte()
			if err != nil {
				return 0, fmt.Errorf("selection cancelled")
			}
			if next != '[' {
				return 0, fmt.Errorf("selection cancelled")
			}
			arrow, err := reader.ReadByte()
			if err != nil {
				return 0, fmt.Errorf("selection cancelled")
			}
			switch arrow {
			case 'A':
				selected--
			case 'B':
				selected++
			default:
			}
		default:
		}

		if selected < 0 {
			selected = len(options) - 1
		}
		if selected >= len(options) {
			selected = 0
		}
	}
}

func renderSelector(out io.Writer, title string, options []selectorOption, selected, previousLines int) int {
	if previousLines > 0 {
		fmt.Fprintf(out, "\033[%dA", previousLines)
	}

	lines := 0
	fmt.Fprint(out, "\033[2K\r")
	fmt.Fprintf(out, "\033[1m%s\033[0m\n", title)
	lines++
	for i, option := range options {
		fmt.Fprint(out, "\033[2K\r")
		if i == selected {
			fmt.Fprintf(out, "\033[36m❯\033[0m %s\n", option.Label)
		} else {
			fmt.Fprintf(out, "  %s\n", option.Label)
		}
		lines++
	}
	fmt.Fprint(out, "\033[2K\r")
	fmt.Fprint(out, "\033[2mUse ↑/↓ to navigate, Enter to select.\033[0m\n")
	lines++
	return lines
}

// extractHost extracts the host portion from a URL.
func extractHost(url string) string {
	url = strings.TrimPrefix(url, "https://")
	url = strings.TrimPrefix(url, "http://")
	if idx := strings.Index(url, "/"); idx >= 0 {
		url = url[:idx]
	}
	return url
}
