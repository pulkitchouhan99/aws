package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"sync"
	"time"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider/types" // Correct import
	"github.com/go-redis/redis/v8"
)

type VerifyEmailRequest struct {
	Email string `json:"email"`
	OTP   string `json:"otp"`
	Role  string `json:"role"` // Role is needed to create the user in Cognito
}

var (
	cognitoClient *cognitoidentityprovider.Client
	redisClient   *redis.Client
	once          sync.Once
)

func getClients(ctx context.Context) (*cognitoidentityprovider.Client, *redis.Client, error) {
	var err error
	once.Do(func() {
		awsEndpointURL := os.Getenv("AWS_ENDPOINT_URL")
		awsRegion := os.Getenv("AWS_REGION")
		redisURL := os.Getenv("REDIS_URL")

		// Configure Cognito Client
		customResolver := aws.EndpointResolverWithOptionsFunc(func(service, region string, options ...interface{}) (aws.Endpoint, error) {
			if awsEndpointURL != "" {
				return aws.Endpoint{
					URL:           awsEndpointURL,
					SigningRegion: awsRegion,
					PartitionID:   "aws",
				}, nil
			}
			return aws.Endpoint{}, &aws.EndpointNotFoundError{}
		})

		cfg, cfgErr := config.LoadDefaultConfig(ctx,
			config.WithRegion(awsRegion),
			config.WithEndpointResolverWithOptions(customResolver),
		)
		if cfgErr != nil {
			err = fmt.Errorf("failed to load AWS config: %w", cfgErr)
			return
		}
		cognitoClient = cognitoidentityprovider.NewFromConfig(cfg)

		// Configure Redis Client
		if redisURL == "" {
			err = fmt.Errorf("REDIS_URL environment variable not set")
			return
		}
		opt, parseErr := redis.ParseURL(redisURL)
		if parseErr != nil {
			err = fmt.Errorf("failed to parse Redis URL: %w", parseErr)
			return
		}
		redisClient = redis.NewClient(opt)
	})
	return cognitoClient, redisClient, err
}

func HandleRequest(ctx context.Context, request events.APIGatewayProxyRequest) (events.APIGatewayProxyResponse, error) {
	var verifyRequest VerifyEmailRequest
	err := json.Unmarshal([]byte(request.Body), &verifyRequest)
	if err != nil {
		return events.APIGatewayProxyResponse{StatusCode: 400, Body: "Invalid request body"}, nil
	}

	cognitoSvc, redisSvc, err := getClients(ctx)
	if err != nil {
		log.Printf("failed to initialize clients: %v", err)
		return events.APIGatewayProxyResponse{StatusCode: 500, Body: "Internal server error"}, nil
	}

	// --- Verify OTP from Redis ---
	redisKey := "onboarding_otp:" + verifyRequest.Email
	storedOTP, err := redisSvc.Get(ctx, redisKey).Result()
	if err == redis.Nil {
		return events.APIGatewayProxyResponse{StatusCode: 400, Body: "Invalid or expired OTP"}, nil
	} else if err != nil {
		log.Printf("failed to get OTP from Redis: %v", err)
		return events.APIGatewayProxyResponse{StatusCode: 500, Body: "Internal server error"}, nil
	}

	if storedOTP != verifyRequest.OTP {
		return events.APIGatewayProxyResponse{StatusCode: 400, Body: "Invalid or expired OTP"}, nil
	}

	// --- Create User in Cognito ---
	userPoolID := os.Getenv("COGNITO_USER_POOL_ID")
	if userPoolID == "" {
		log.Println("COGNITO_USER_POOL_ID not set")
		return events.APIGatewayProxyResponse{StatusCode: 500, Body: "Internal server error: Cognito User Pool not configured"}, nil
	}

	_, err = cognitoSvc.AdminCreateUser(ctx, &cognitoidentityprovider.AdminCreateUserInput{
		UserPoolId:        aws.String(userPoolID),
		Username:          aws.String(verifyRequest.Email),
		TemporaryPassword: aws.String(fmt.Sprintf("TempPass%d!", time.Now().Unix())),
		UserAttributes: []types.AttributeType{ // Corrected type
			{Name: aws.String("email"), Value: aws.String(verifyRequest.Email)},
			{Name: aws.String("email_verified"), Value: aws.String("true")},
			{Name: aws.String("custom:role"), Value: aws.String(verifyRequest.Role)},
		},
		MessageAction: "SUPPRESS", // Suppress the default welcome email
	})

	if err != nil {
		log.Printf("failed to create user in Cognito: %v", err)
		return events.APIGatewayProxyResponse{StatusCode: 500, Body: "Failed to create user"}, nil
	}

	// --- Clean up OTP from Redis ---
	err = redisSvc.Del(ctx, redisKey).Err()
	if err != nil {
		// Log the error but don't fail the request, as the user is already created.
		log.Printf("failed to delete OTP from Redis: %v", err)
	}

	return events.APIGatewayProxyResponse{
		StatusCode: 200,
		Headers:    map[string]string{"Content-Type": "application/json"},
		Body:       `{"message": "Email verified and user created successfully"}`,
	}, nil
}

func main() {
	lambda.Start(HandleRequest)
}