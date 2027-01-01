resource "casdoor_application" "portal" {
  name          = "app-acme-portal"
  organization  = casdoor_organization.acme.name
  display_name  = "Acme Portal"
  cert          = casdoor_cert.acme.name
  redirect_uris = ["https://portal.acme.example.com/callback"]
  grant_types   = ["authorization_code", "refresh_token"]

  enable_password = true
  enable_sign_up  = true

  providers = [
    {
      name        = casdoor_provider.github.name
      owner       = "admin"
      can_sign_in = true
      can_sign_up = true
      rule        = "None"
    },
  ]

  # Sign up with an email code and no password.
  signup_items = [
    { name = "ID", visible = false, required = true, rule = "Random" },
    { name = "Username", visible = true, required = true },
    { name = "Display name", visible = true, required = true },
    { name = "Password", visible = false, required = false },
    { name = "Confirm password", visible = false, required = false },
    { name = "Email", visible = true, required = true, rule = "Normal" },
    { name = "Phone", visible = false, required = false },
    { name = "Agreement", visible = false, required = false },
  ]

  # Hide "Forgot password?". The items keep Casdoor's default CSS.
  signin_items = [
    { name = "Back button", visible = true },
    { name = "Languages", visible = true },
    { name = "Logo", visible = true },
    { name = "Signin methods", visible = true },
    { name = "Username", visible = true },
    { name = "Password", visible = true },
    { name = "Verification code", visible = true },
    { name = "Agreement", visible = true },
    { name = "Forgot password?", visible = false },
    { name = "Login button", visible = true },
    { name = "Signup link", visible = true },
    { name = "Providers", visible = true },
  ]
}

output "portal_client_id" {
  value = casdoor_application.portal.client_id
}

output "portal_client_secret" {
  value     = casdoor_application.portal.client_secret
  sensitive = true
}
