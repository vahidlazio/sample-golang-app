package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/SigNoz/sample-golang-app/controllers"
	"github.com/SigNoz/sample-golang-app/metrics"
	"github.com/SigNoz/sample-golang-app/models"
	"google.golang.org/grpc/credentials"

	"github.com/gin-gonic/gin"
	o "github.com/open-feature/go-sdk/openfeature"
	c "github.com/spotify/confidence-sdk-go/pkg/confidence"
	p "github.com/spotify/confidence-sdk-go/pkg/provider"
	"go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"

	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

var (
	serviceName          = os.Getenv("SERVICE_NAME")
	collectorURL         = os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")
	insecure             = os.Getenv("INSECURE_MODE")
	confidenceClientSecret = os.Getenv("CONFIDENCE_CLIENT_SECRET")
)

func initTracer() func(context.Context) error {

	var secureOption otlptracegrpc.Option

	if strings.ToLower(insecure) == "false" || insecure == "0" || strings.ToLower(insecure) == "f" {
		secureOption = otlptracegrpc.WithTLSCredentials(credentials.NewClientTLSFromCert(nil, ""))
	} else {
		secureOption = otlptracegrpc.WithInsecure()
	}

	exporter, err := otlptrace.New(
		context.Background(),
		otlptracegrpc.NewClient(
			secureOption,
			otlptracegrpc.WithEndpoint(collectorURL),
		),
	)

	if err != nil {
		log.Fatalf("Failed to create exporter: %v", err)
	}
	resources, err := resource.New(
		context.Background(),
		resource.WithAttributes(
			attribute.String("service.name", serviceName),
			attribute.String("library.language", "go"),
		),
	)
	if err != nil {
		log.Fatalf("Could not set resources: %v", err)
	}

	otel.SetTracerProvider(
		sdktrace.NewTracerProvider(
			sdktrace.WithSampler(sdktrace.AlwaysSample()),
			sdktrace.WithBatcher(exporter),
			sdktrace.WithResource(resources),
		),
	)
	return exporter.Shutdown
}

func initConfidence() *o.Client {
	if confidenceClientSecret == "" {
		log.Println("Warning: CONFIDENCE_CLIENT_SECRET not set, using placeholder")
		confidenceClientSecret = "placeholder-secret"
	}

	confidenceSdk := c.NewConfidenceBuilder().SetAPIConfig(*c.NewAPIConfig(confidenceClientSecret)).Build()
	confidenceProvider := p.NewFlagProvider(confidenceSdk)

	o.SetProvider(confidenceProvider)
	client := o.NewClient("sample-golang-app")

	log.Println("Confidence OpenFeature SDK initialized successfully")
	return client
}

func main() {

	cleanup := initTracer()
	defer cleanup(context.Background())

	provider := metrics.InitMeter()
	defer provider.Shutdown(context.Background())

	meter := provider.Meter("sample-golang-app")
	metrics.GenerateMetrics(meter)

	// Initialize Confidence OpenFeature SDK
	confidenceClient := initConfidence()

	// Resolve the books-api-features flag
	ctx := context.Background()
	evaluationContext := o.NewEvaluationContext("", map[string]interface{}{
		"service": "books-api",
		"env":     "production",
	})

	// Get the entire flag object to inspect all properties
	flagValue, err := confidenceClient.ObjectValue(ctx, "books-api-features", map[string]interface{}{}, evaluationContext)
	if err != nil {
		log.Printf("Error resolving flag 'books-api-features': %v", err)
	} else {
		fmt.Printf("\n=== Confidence Feature Flag Resolution ===\n")
		fmt.Printf("Flag: books-api-features\n")
		fmt.Printf("Resolved Value: %+v\n", flagValue)
		fmt.Printf("=========================================\n\n")
	}

	// Resolve individual properties from the flag
	enableTracing, _ := confidenceClient.BooleanValue(ctx, "books-api-features.enable_tracing", true, evaluationContext)
	maxResults, _ := confidenceClient.FloatValue(ctx, "books-api-features.max_results", 100.0, evaluationContext)
	enableMetrics, _ := confidenceClient.BooleanValue(ctx, "books-api-features.enable_metrics", true, evaluationContext)

	fmt.Printf("Feature Configuration:\n")
	fmt.Printf("  - Enable Tracing: %v\n", enableTracing)
	fmt.Printf("  - Max Results: %.0f\n", maxResults)
	fmt.Printf("  - Enable Metrics: %v\n\n", enableMetrics)

	r := gin.Default()
	r.Use(otelgin.Middleware(serviceName))
	// Connect to database
	models.ConnectDatabase()

	// Routes
	r.GET("/books", controllers.FindBooks)
	r.GET("/books/:id", controllers.FindBook)
	r.POST("/books", controllers.CreateBook)
	r.PATCH("/books/:id", controllers.UpdateBook)
	r.DELETE("/books/:id", controllers.DeleteBook)

	// Run the server
	r.Run(":8090")
}
