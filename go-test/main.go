package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/joho/godotenv"
)

type StartOnboardingRequest struct {
	Email string `json:"email"`
	Role  string `json:"role"`
}

type OnboardingStartedEvent struct {
	Email string `json:"email"`
	Role  string `json:"role"`
}

var sqsClient *sqs.Client

func init() {
	err := godotenv.Load()
	if err != nil {
		log.Fatal("Error loading .env file")
	}

	cfg, err := config.LoadDefaultConfig(context.TODO(),
		config.WithRegion(os.Getenv("AWS_REGION")),
	)
	if err != nil {
		log.Fatalf("unable to load SDK config, %v", err)
	}

	sqsClient = sqs.NewFromConfig(cfg)
}

func HandleRequest(ctx context.Context, request StartOnboardingRequest) (string, error) {
	fmt.Printf("Starting onboarding for email: %s, role: %s\n", request.Email, request.Role)

	event := OnboardingStartedEvent{
		Email: request.Email,
		Role:  request.Role,
	}

	eventBody, err := json.Marshal(event)
	if err != nil {
		return "", fmt.Errorf("failed to marshal event: %w", err)
	}

	_, err = sqsClient.SendMessage(ctx, &sqs.SendMessageInput{
		QueueUrl:    aws.String(os.Getenv("SQS_QUEUE_URL")),
		MessageBody: aws.String(string(eventBody)),
	})
	if err != nil {
		return "", fmt.Errorf("failed to send message to SQS: %w", err)
	}

	return "Onboarding started", nil
}

func main() {
	lambda.Start(HandleRequest)
}
