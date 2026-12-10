<?php

declare(strict_types=1);

namespace Tests\Feature\Domain\SignUp;

use App\Domain\SignUp\Notifications\AccessRequested;
use Illuminate\Notifications\AnonymousNotifiable;
use Illuminate\Support\Facades\Notification;
use Tests\TestCase;

/** A request for access from the public site, emailed while sign-up is closed. */
final class AccessRequestTest extends TestCase
{
    protected function setUp(): void
    {
        parent::setUp();
        Notification::fake();
        config([
            'access_requests.to' => 'owner@example.com',
            'access_requests.return_url' => 'https://platform.example.com/request-access/',
        ]);
    }

    public function test_a_form_post_emails_the_owner_and_returns_the_browser_to_the_site(): void
    {
        $this->post('/api/site/access-requests', [
            'name' => 'Ada Lovelace',
            'email' => 'ada@example.com',
            'company' => 'Analytical Engines',
            'phone' => '+1 555 0100',
            'message' => 'We have forty meters to connect.',
        ])->assertStatus(303)->assertRedirect('https://platform.example.com/request-access/?sent=1');

        Notification::assertSentTo(new AnonymousNotifiable, AccessRequested::class, function (AccessRequested $notification, array $channels, AnonymousNotifiable $notifiable): bool {
            $mail = $notification->toMail($notifiable);

            return $notifiable->routes['mail'] === 'owner@example.com'
                && $mail->subject === 'Access request: Ada Lovelace (Analytical Engines)'
                && $mail->replyTo === [['ada@example.com', 'Ada Lovelace']]
                && in_array('We have forty meters to connect.', $mail->introLines, true);
        });
    }

    public function test_a_json_caller_gets_202_or_the_validation_errors(): void
    {
        $this->postJson('/api/site/access-requests', ['name' => 'Ada', 'email' => 'ada@example.com'])->assertStatus(202);
        $this->postJson('/api/site/access-requests', ['name' => 'Ada', 'email' => 'not an address'])
            ->assertUnprocessable()->assertJsonValidationErrors('email');

        Notification::assertSentTimes(AccessRequested::class, 1);
    }

    public function test_an_invalid_form_returns_the_browser_with_an_error_and_sends_nothing(): void
    {
        $this->post('/api/site/access-requests', ['name' => '', 'email' => 'ada@example.com'])
            ->assertRedirect('https://platform.example.com/request-access/?error=1');

        Notification::assertNothingSent();
    }

    public function test_the_hidden_field_answers_as_sent_without_emailing(): void
    {
        $this->post('/api/site/access-requests', ['name' => 'Bot', 'email' => 'bot@example.com', 'website' => 'https://spam.example'])
            ->assertRedirect('https://platform.example.com/request-access/?sent=1');

        Notification::assertNothingSent();
    }

    public function test_the_form_is_off_until_an_address_is_set(): void
    {
        config(['access_requests.to' => '']);

        $this->postJson('/api/site/access-requests', ['name' => 'Ada', 'email' => 'ada@example.com'])->assertNotFound();
    }

    public function test_one_address_cannot_flood_the_inbox(): void
    {
        foreach (range(1, 5) as $_) {
            $this->postJson('/api/site/access-requests', ['name' => 'Ada', 'email' => 'ada@example.com'])->assertStatus(202);
        }

        $this->postJson('/api/site/access-requests', ['name' => 'Ada', 'email' => 'ada@example.com'])->assertStatus(429);
    }
}
