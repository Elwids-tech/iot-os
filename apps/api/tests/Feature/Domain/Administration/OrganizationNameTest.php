<?php

declare(strict_types=1);

namespace Tests\Feature\Domain\Administration;

use App\Domain\Audit\Models\Activity;
use App\Domain\Shared\Models\Organization;
use App\Domain\Shared\Models\User;
use Database\Seeders\DatabaseSeeder;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Notification;
use Tests\TestCase;

/** An organization's administrators rename it. */
final class OrganizationNameTest extends TestCase
{
    use RefreshDatabase;

    private Organization $acme;

    private Organization $northstar;

    /** Administrator of Acme, moderator of Northstar. */
    private User $administrator;

    private User $member;

    protected function setUp(): void
    {
        parent::setUp();
        $this->seed(DatabaseSeeder::class);
        Notification::fake();
        $this->acme = Organization::where('slug', 'acme-manufacturing')->firstOrFail();
        $this->northstar = Organization::where('slug', 'northstar-utilities')->firstOrFail();
        $this->administrator = User::where('email', 'shared.operator@example.test')->firstOrFail();
        $this->member = User::where('email', 'acme.member@example.test')->firstOrFail();
    }

    public function test_an_administrator_renames_the_organization_and_the_change_is_logged(): void
    {
        $this->actingAs($this->administrator, 'sanctum');
        $slug = $this->acme->slug;

        $this->putJson("/api/v1/organizations/{$this->acme->uuid}/name", ['name' => '  Acme Industries  '])
            ->assertOk()
            ->assertJsonPath('data.uuid', $this->acme->uuid)
            ->assertJsonPath('data.name', 'Acme Industries');

        $this->acme->refresh();
        $this->assertSame('Acme Industries', $this->acme->name);
        $this->assertSame($slug, $this->acme->slug);

        $entry = Activity::query()->where('event', 'organization.updated')->sole();
        $this->assertSame($this->acme->id, $entry->organization_id);
        $this->assertSame($this->administrator->id, (int) $entry->causer_id);

        // The context the portal reads carries the new name.
        $this->assertContains('Acme Industries', collect($this->getJson('/api/v1/me')->assertOk()->json('data.organizations'))->pluck('name')->all());

        // Saving the same name again changes nothing and logs nothing.
        $this->putJson("/api/v1/organizations/{$this->acme->uuid}/name", ['name' => 'Acme Industries'])->assertOk();
        $this->assertSame(1, Activity::query()->where('event', 'organization.updated')->count());
    }

    public function test_the_name_must_be_given_and_fit(): void
    {
        $this->actingAs($this->administrator, 'sanctum');
        $url = "/api/v1/organizations/{$this->acme->uuid}/name";

        $this->putJson($url, [])->assertUnprocessable()->assertJsonValidationErrors('name');
        $this->putJson($url, ['name' => '   '])->assertUnprocessable()->assertJsonValidationErrors('name');
        $this->putJson($url, ['name' => str_repeat('a', 256)])->assertUnprocessable()->assertJsonValidationErrors('name');
        $this->putJson($url, ['name' => ['Acme']])->assertUnprocessable()->assertJsonValidationErrors('name');
        $this->assertSame('Acme Manufacturing', $this->acme->fresh()->name);
    }

    public function test_members_without_the_permission_and_outsiders_cannot_rename(): void
    {
        $this->actingAs($this->member, 'sanctum')
            ->putJson("/api/v1/organizations/{$this->acme->uuid}/name", ['name' => 'Taken over'])
            ->assertForbidden();

        $this->actingAs($this->member, 'sanctum')
            ->putJson("/api/v1/organizations/{$this->northstar->uuid}/name", ['name' => 'Taken over'])
            ->assertNotFound();

        $this->assertNotSame('Taken over', $this->acme->fresh()->name);
        $this->assertNotSame('Taken over', $this->northstar->fresh()->name);
    }

    public function test_guests_cannot_rename(): void
    {
        $this->withHeader('Origin', 'http://localhost')
            ->putJson("/api/v1/organizations/{$this->acme->uuid}/name", ['name' => 'Anyone'])
            ->assertUnauthorized();
    }
}
