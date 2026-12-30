-- An entity's own icon and color, so that a place is found at a glance in the tree. Without
-- them the application shows the icon of the entity's type, uncolored.
alter table public.entities
    add column icon varchar(40),
    add column color char(7),
    add constraint entities_color check (color ~ '^#[0-9a-f]{6}$');
