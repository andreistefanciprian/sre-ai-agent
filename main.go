package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/andreistefanciprian/sre-ai-agent/internal/agent"
	"github.com/andreistefanciprian/sre-ai-agent/internal/gh"
	"github.com/andreistefanciprian/sre-ai-agent/internal/k8s"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

func main() {
	namespace := flag.String("namespace", "default", "Kubernetes namespace to monitor (use empty string \"\" for all namespaces)")
	resyncPeriod := flag.Duration("resync", 30*time.Second, "Resync period for the informer")
	issueWaitPeriod := flag.Duration("issue-wait", 15*time.Second, "Time to wait before reporting pod issues (avoids transient issues)")
	logLevel := flag.String("log-level", "info", "Logging level: debug, info, warn, error")
	listOnly := flag.Bool("list", false, "List current pods and exit (don't watch)")

	// GitHub integration flag (credentials via environment variables only)
	enableGitHub := flag.Bool("github", false, "Enable GitHub issue creation (configure via GITHUB_* env vars)")

	// LLM analysis flag (credentials via environment variables only)
	enableLLM := flag.Bool("llm", false, "Enable LLM analysis of pod issues (configure via OPENAI_* env vars)")

	flag.Parse()

	// Parse log level
	var level k8s.LogLevel
	switch strings.ToLower(*logLevel) {
	case "debug":
		level = k8s.LogLevelDebug
	case "info":
		level = k8s.LogLevelInfo
	case "warn":
		level = k8s.LogLevelWarn
	case "error":
		level = k8s.LogLevelError
	default:
		log.Fatalf("Invalid log level: %s (valid: debug, info, warn, error)", *logLevel)
	}
	logger := k8s.NewLogger(level)

	// Get Kubernetes configuration
	config, err := k8s.GetKubeConfig()
	if err != nil {
		log.Fatalf("Error getting kubeconfig: %v", err)
	}

	// Create Kubernetes clientset
	clientset, err := kubernetes.NewForConfig(config)
	if err != nil {
		log.Fatalf("Error creating clientset: %v", err)
	}

	// Test connection by listing namespaces (validates cluster access)
	if *namespace != "" {
		// If specific namespace is provided, verify it exists
		_, err = clientset.CoreV1().Namespaces().Get(context.TODO(), *namespace, metav1.GetOptions{})
		if err != nil {
			log.Fatalf("Error connecting to cluster or namespace '%s' not found: %v", *namespace, err)
		}
	} else {
		// If watching all namespaces, just verify we can list namespaces
		_, err = clientset.CoreV1().Namespaces().List(context.TODO(), metav1.ListOptions{Limit: 1})
		if err != nil {
			log.Fatalf("Error connecting to cluster: %v", err)
		}
	}

	log.Printf("Successfully connected to Kubernetes cluster\n")

	// Create pod monitor
	monitor := k8s.NewPodMonitor(clientset, *namespace, *resyncPeriod, *issueWaitPeriod, logger)

	// Set up GitHub integration if enabled
	if *enableGitHub {
		ghClient, err := gh.NewClientFromEnv()
		if err != nil {
			log.Fatalf("Failed to create GitHub client: %v", err)
		}

		clusterName := os.Getenv("CLUSTER_NAME")
		reporter := gh.NewIssueReporter(ghClient, clusterName)
		monitor.SetIssueReporter(reporter)
		log.Printf("GitHub integration enabled (auth: %s): issues will be created in %s/%s with label 'sre-agent'",
			ghClient.GetAuthType(), ghClient.GetOwner(), ghClient.GetRepo())
	}

	// Set up LLM analysis if enabled
	if *enableLLM {
		llmClient, err := agent.NewClientFromEnv()
		if err != nil {
			log.Fatalf("Failed to create LLM client: %v", err)
		}

		analyzer := agent.NewAnalyzer(llmClient)
		monitor.SetAnalyzer(analyzer)
		log.Printf("LLM analysis enabled (model: %s): issues will be analyzed before reporting",
			llmClient.GetModel())
	}

	// Create context for graceful shutdown
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Start the informer
	if err := monitor.Start(ctx); err != nil {
		log.Fatalf("Error starting monitor: %v", err)
	}

	// If list-only mode, show pods and exit
	if *listOnly {
		monitor.ListCurrentPods()
		return
	}

	// Show current state
	monitor.ListCurrentPods()

	fmt.Println("=== Watching for Pod events ===")
	fmt.Println("Press Ctrl+C to stop...")
	fmt.Println()

	// Keep running until interrupted
	<-ctx.Done()
}
