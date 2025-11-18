package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/session"
	"github.com/aws/aws-sdk-go/service/cognitoidentityprovider"
	"github.com/aws/aws-sdk-go/service/sqs"
	"github.com/google/uuid"
	"github.com/joho/godotenv"
)

type OnboardingRequest struct {
	Email string `json:"email"`
	Role  string `json:"role"`
}

type OnboardingCommand struct {
	UserID    string `json:"userId"`
	Email     string `json:"email"`
	Role      string `json:"role"`
	RequestID string `json:"requestId"`
}

var (
	cognitoClient *cognitoidentityprovider.CognitoIdentityProvider
	sqsClient     *sqs.SQS
	userPoolID    string
	clientID      string
	sqsQueueURL   string
)

func init() {
	if os.Getenv("LOCALSTACK") == "true" {
		_ = godotenv.Load("../../.env")
	}

	awsConfig := &aws.Config{
		Region: aws.String(os.Getenv("AWS_REGION")),
	}

	if endpoint := os.Getenv("AWS_ENDPOINT_URL"); endpoint != "" {
		awsConfig.Endpoint = aws.String(endpoint)
		awsConfig.S3ForcePathStyle = aws.Bool(true)
	}

	sess, err := session.NewSession(awsConfig)
	if err != nil {
		log.Fatalf("Failed to create AWS session: %v", err)
	}

	cognitoClient = cognitoidentityprovider.New(sess)
	sqsClient = sqs.New(sess)

	userPoolID = os.Getenv("COGNITO_USER_POOL_ID")
	clientID = os.Getenv("COGNITO_CLIENT_ID")
	sqsQueueURL = os.Getenv("SQS_QUEUE_URL")

	if userPoolID == "" || clientID == "" || sqsQueueURL == "" {
		log.Fatalf("Missing environment variables: COGNITO_USER_POOL_ID, COGNITO_CLIENT_ID, SQS_QUEUE_URL")
	}
}

func HandleRequest(ctx context.Context, request events.APIGatewayProxyRequest) (events.APIGatewayProxyResponse, error) {
	var onboardingRequest OnboardingRequest
	err := json.Unmarshal([]byte(request.Body), &onboardingRequest)
	if err != nil {
		log.Printf("Error unmarshalling request: %v", err)
		return events.APIGatewayProxyResponse{StatusCode: 400, Body: "Invalid request body"}, nil
	}

	userID := uuid.New().String()

	// Create user in Cognito
	_, err = cognitoClient.AdminCreateUser(&cognitoidentityprovider.AdminCreateUserInput{
		UserPoolId:     aws.String(userPoolID),
		Username:       aws.String(onboardingRequest.Email),
		TemporaryPassword: aws.String(uuid.New().String()), // Generate a temporary password
		UserAttributes: []*cognitoidentityprovider.AttributeType{
			{
				Name:  aws.String("email"),
				Value: aws.String(onboardingRequest.Email),
			},
			{
				Name:  aws.String("custom:role"),
				Value: aws.String(onboardingRequest.Role),
			},
			{
				Name:  aws.String("email_verified"),
				Value: aws.String("true"),
			},
		},
	})
	if err != nil {
		log.Printf("Error creating user in Cognito: %v", err)
		return events.APIGatewayProxyResponse{StatusCode: 500, Body: fmt.Sprintf("Error creating user: %v", err)}, nil
	}

	// Send message to SQS
	onboardingCommand := OnboardingCommand{
		UserID:    userID,
		Email:     onboardingRequest.Email,
		Role:      onboardingRequest.Role,
		RequestID: request.RequestContext.RequestID,
	}

	messageBody, err := json.Marshal(onboardingCommand)
	if err != nil {
		log.Printf("Error marshalling onboarding command: %v", err)
		return events.APIGatewayProxyResponse{StatusCode: 500, Body: "Error processing request"}, nil
	}

	_, err = sqsClient.SendMessage(&sqs.SendMessageInput{
		MessageBody: aws.String(string(messageBody)),
		QueueUrl:    aws.String(sqsQueueURL),
	})
	if err != nil {
		log.Printf("Error sending message to SQS: %v", err)
		return events.APIGatewayProxyResponse{StatusCode: 500, Body: "Error processing request"}, nil
	}

	return events.APIGatewayProxyResponse{
		StatusCode: 200,
		Body:       fmt.Sprintf("User %s onboarded successfully", onboardingRequest.Email),
	}, nil
}

func main() {
	lambda.Start(HandleRequest)
}
