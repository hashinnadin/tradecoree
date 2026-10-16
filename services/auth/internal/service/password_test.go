package service

import "testing"

func TestHashAndVerifyPassword(t *testing.T) {
	password := "StrongPassword123!"

	hash, err := HashPassword(password)
	if err != nil {
		t.Fatalf("HashPassword failed: %v", err)
	}

	if hash == password {
		t.Fatal("password must not be stored as plain text")
	}

	ok, err := VerifyPassword(password, hash)
	if err != nil {
		t.Fatalf("VerifyPassword failed: %v", err)
	}

	if !ok {
		t.Fatal("correct password should be verified")
	}
}

func TestWrongPassword(t *testing.T) {
	hash, err := HashPassword("StrongPassword123!")
	if err != nil {
		t.Fatalf("HashPassword failed: %v", err)
	}

	ok, err := VerifyPassword("WrongPassword123!", hash)
	if err != nil {
		t.Fatalf("VerifyPassword failed: %v", err)
	}

	if ok {
		t.Fatal("wrong password should not be verified")
	}
}

func TestPasswordHashesUseDifferentSalts(t *testing.T) {
	password := "StrongPassword123!"

	hash1, err := HashPassword(password)
	if err != nil {
		t.Fatalf("first hash failed: %v", err)
	}

	hash2, err := HashPassword(password)
	if err != nil {
		t.Fatalf("second hash failed: %v", err)
	}

	if hash1 == hash2 {
		t.Fatal("hashes should differ because each password hash uses a random salt")
	}
}
