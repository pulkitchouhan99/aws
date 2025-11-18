package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math/rand"
	"os"
	"sync"
	"time"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/ses"
	"github.com/aws/aws-sdk-go-v2/service/ses/types"
	"github.com/go-redis/redis/v8"
)

type OnboardingStartedEvent struct {
	Email string `json:"email"`
	Role  string `json:"role"`
}

var (
	sesClient   *ses.Client
	redisClient *redis.Client
	once        sync.Once
)

func getClients(ctx context.Context) (*ses.Client, *redis.Client, error) {
	var err error
	once.Do(func() {
		awsEndpointURL := os.Getenv("AWS_ENDPOINT_URL")
		awsRegion := os.Getenv("AWS_REGION")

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
			err = cfgErr
			return
		}
		sesClient = ses.NewFromConfig(cfg)

		redisURL := os.Getenv("REDIS_URL")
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
	return sesClient, redisClient, err
}

func generateOTP() string {
	return fmt.Sprintf("%06d", rand.Intn(1000000))
}

func HandleRequest(ctx context.Context, sqsEvent events.SQSEvent) error {
	sesSvc, redisSvc, err := getClients(ctx)
	if err != nil {
		log.Printf("failed to initialize clients: %v", err)
		return err
	}

	for _, message := range sqsEvent.Records {
		fmt.Printf("Processing message %s\n", message.MessageId)

		var event OnboardingStartedEvent
		err := json.Unmarshal([]byte(message.Body), &event)
		if err != nil {
			log.Printf("failed to unmarshal message body: %v", err)
			continue
		}

		otp := generateOTP()
		fmt.Printf("Generated OTP %s for %s\n", otp, event.Email)

		err = redisSvc.Set(ctx, "onboarding_otp:"+event.Email, otp, 15*time.Minute).Err()
		if err != nil {
			log.Printf("failed to store OTP in Redis for email %s: %v", event.Email, err)
			return err
		}
		fmt.Printf("Stored OTP for %s in Redis\n", event.Email)

		sender := os.Getenv("SES_SENDER_EMAIL")
		recipient := event.Email

		emailInput := &ses.SendEmailInput{
			Destination: &types.Destination{
				ToAddresses: []string{recipient},
			},
			Message: &types.Message{
				Body: &types.Body{
					Html: &types.Content{
						Charset: aws.String("UTF-8"),
						Data:    aws.String(fmt.Sprintf("<h1>Welcome!</h1><p>Your verification link is: http://localhost:3000/verify?email=%s&otp=%s</p>", recipient, otp)),
					},
					Text: &types.Content{
						Charset: aws.String("UTF-8"),
						Data:    aws.String(fmt.Sprintf("Welcome! Your verification link is: http://localhost:3000/verify?email=%s&otp=%s", recipient, otp)),
					},
				},
				Subject: &types.Content{
					Charset: aws.String("UTF-8"),
					Data:    aws.String("Complete your onboarding"),
				},
			},
			Source: aws.String(sender),
		}

		_, err = sesSvc.SendEmail(ctx, emailInput)
		if err != nil {
			log.Printf("failed to send email to %s: %v", recipient, err)
			// Do not return error, just log it.
			// This is to prevent the lambda from being re-invoked.
		}
		fmt.Printf("Sent onboarding email to %s\n", event.Email)
	}
	return nil
}

func main() {
	rand.Seed(time.Now().UnixNano())
	lambda.Start(HandleRequest)
}
